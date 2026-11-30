package quic

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"io"
	"math/big"
	"net"
	"strconv"
	"sync"
	"testing"
	"time"

	"noaHandler/p2p/identity"
)

const testTimeout = 5 * time.Second

func testIdentity(t *testing.T) *identity.Identity {
	t.Helper()
	ident, err := identity.LoadOrCreate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return ident
}

func loopbackAddr(t *testing.T, ln *Listener) string {
	t.Helper()
	addr, ok := ln.Addr().(*net.UDPAddr)
	if !ok {
		t.Fatalf("unexpected listener address type: %T", ln.Addr())
	}
	return net.JoinHostPort("127.0.0.1", strconv.Itoa(addr.Port))
}

func dialContext(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	return context.WithTimeout(context.Background(), testTimeout)
}

func TestListenDialAcceptEcho(t *testing.T) {
	serverID := testIdentity(t)
	clientID := testIdentity(t)

	ln, err := Listen(0, serverID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	msg := []byte("noa-quic-echo-payload")
	clientRead := make(chan struct{})
	var once sync.Once
	signal := func() { once.Do(func() { close(clientRead) }) }
	defer signal()

	serverDone := make(chan error, 1)
	go func() {
		conn, err := ln.Accept(context.Background())
		if err != nil {
			serverDone <- err
			return
		}
		buf := make([]byte, len(msg))
		if _, err := io.ReadFull(conn, buf); err != nil {
			serverDone <- err
			_ = conn.Close()
			return
		}
		if _, err := conn.Write(buf); err != nil {
			serverDone <- err
			_ = conn.Close()
			return
		}
		<-clientRead
		serverDone <- conn.Close()
	}()

	ctx, cancel := dialContext(t)
	defer cancel()
	conn, err := Dial(ctx, loopbackAddr(t, ln), clientID)
	if err != nil {
		t.Fatal(err)
	}
	if conn.LocalAddr() == nil || conn.RemoteAddr() == nil {
		t.Fatal("missing local or remote address")
	}

	if _, err := conn.Write(msg); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len(msg))
	if _, err := io.ReadFull(conn, got); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, msg) {
		t.Fatalf("echo mismatch: got %q, want %q", got, msg)
	}

	signal()
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-serverDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(testTimeout):
		t.Fatal("server connection did not close in time")
	}
}

func TestListenerCloseReleasesAccept(t *testing.T) {
	ln, err := Listen(0, testIdentity(t))
	if err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		_, err := ln.Accept(context.Background())
		done <- err
	}()

	time.Sleep(50 * time.Millisecond)
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected Accept to fail after Close")
		}
	case <-time.After(testTimeout):
		t.Fatal("Accept did not unblock after Close")
	}

	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := ln.Accept(context.Background()); err == nil {
		t.Fatal("expected Accept to fail on closed listener")
	}
}

func TestConnDeadlineAndClose(t *testing.T) {
	ln, err := Listen(0, testIdentity(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })

	clientClosed := make(chan struct{})
	serverReady := make(chan struct{})
	var once sync.Once
	signal := func() { once.Do(func() { close(clientClosed) }) }
	defer signal()

	serverDone := make(chan error, 1)
	go func() {
		conn, err := ln.Accept(context.Background())
		if err != nil {
			close(serverReady)
			serverDone <- err
			return
		}
		close(serverReady)
		<-clientClosed
		serverDone <- conn.Close()
	}()

	ctx, cancel := dialContext(t)
	defer cancel()
	conn, err := Dial(ctx, loopbackAddr(t, ln), testIdentity(t))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write([]byte("x")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-serverReady:
	case <-time.After(testTimeout):
		t.Fatal("server did not accept connection in time")
	}

	if err := conn.SetReadDeadline(time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 1)
	if _, err := conn.Read(buf); err == nil {
		t.Fatal("expected read deadline error")
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}
	if err := conn.SetWriteDeadline(time.Time{}); err != nil {
		t.Fatal(err)
	}

	signal()
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}

	select {
	case err := <-serverDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(testTimeout):
		t.Fatal("server connection did not close in time")
	}
}

func TestDialRejectsInvalidAddress(t *testing.T) {
	if _, err := Dial(context.Background(), "not-an-address", testIdentity(t)); err == nil {
		t.Fatal("expected invalid address to fail")
	}
}

func TestVerifyPeerCertificate(t *testing.T) {
	cert, err := testIdentity(t).TLSCertificate()
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyPeerCertificate(cert.Certificate, nil); err != nil {
		t.Fatalf("valid noa certificate rejected: %v", err)
	}
	if err := verifyPeerCertificate(nil, nil); err == nil {
		t.Fatal("expected empty certificate chain to fail")
	}
	if err := verifyPeerCertificate([][]byte{[]byte("garbage")}, nil); err == nil {
		t.Fatal("expected malformed certificate to fail")
	}

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	if err := verifyPeerCertificate([][]byte{der}, nil); err == nil {
		t.Fatal("expected non-ed25519 certificate to fail")
	}
}
