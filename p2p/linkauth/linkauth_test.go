package linkauth

import (
	"encoding/base64"
	"net"
	"sync"
	"testing"

	"noaHandler/p2p/identity"
)

func newIdentity(t *testing.T) *identity.Identity {
	t.Helper()
	ident, err := identity.LoadOrCreate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return ident
}

func runHandshake(clientIdent, serverIdent *identity.Identity, expectedPeerID string) (string, string, error, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", "", err, err
	}
	defer listener.Close()
	clientConn, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		return "", "", err, err
	}
	serverConn, err := listener.Accept()
	if err != nil {
		clientConn.Close()
		return "", "", err, err
	}

	var peerC, peerS string
	var errC, errS error
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		defer clientConn.Close()
		peerC, errC = Client(clientConn, clientIdent, expectedPeerID)
		if errC != nil {
			serverConn.Close()
		}
	}()
	go func() {
		defer wg.Done()
		defer serverConn.Close()
		peerS, errS = Server(serverConn, serverIdent)
		if errS != nil {
			clientConn.Close()
		}
	}()
	wg.Wait()
	return peerC, peerS, errC, errS
}

func TestMutualAuthSuccess(t *testing.T) {
	clientIdent := newIdentity(t)
	serverIdent := newIdentity(t)

	peerC, peerS, errC, errS := runHandshake(clientIdent, serverIdent, serverIdent.DeviceID())
	if errC != nil {
		t.Fatalf("client: %v", errC)
	}
	if errS != nil {
		t.Fatalf("server: %v", errS)
	}
	if peerC != serverIdent.DeviceID() {
		t.Fatalf("client peer id = %q, want %q", peerC, serverIdent.DeviceID())
	}
	if peerS != clientIdent.DeviceID() {
		t.Fatalf("server peer id = %q, want %q", peerS, clientIdent.DeviceID())
	}
}

func TestWrongExpectedPeerID(t *testing.T) {
	clientIdent := newIdentity(t)
	serverIdent := newIdentity(t)
	stranger := newIdentity(t)

	_, _, errC, errS := runHandshake(clientIdent, serverIdent, stranger.DeviceID())
	if errC == nil {
		t.Fatal("expected client to reject wrong expected peer id")
	}
	if errS == nil {
		t.Fatal("expected server to reject hello signed for a different peer")
	}
}

func TestTamperedHelloAckSignature(t *testing.T) {
	clientIdent := newIdentity(t)
	serverIdent := newIdentity(t)
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	go func() {
		defer serverConn.Close()
		var hello message
		if err := readMessage(serverConn, &hello); err != nil {
			return
		}
		ack := message{
			Type:      msgHelloAck,
			DeviceID:  serverIdent.DeviceID(),
			PublicKey: serverIdent.PublicKeyBase64(),
			Nonce:     hello.Nonce,
			Signature: base64.StdEncoding.EncodeToString([]byte("tampered")),
		}
		_ = writeMessage(serverConn, ack)
	}()

	if _, err := Client(clientConn, clientIdent, serverIdent.DeviceID()); err == nil {
		t.Fatal("expected client to reject tampered hello_ack signature")
	}
}

func TestTamperedHelloSignature(t *testing.T) {
	clientIdent := newIdentity(t)
	serverIdent := newIdentity(t)
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	go func() {
		defer clientConn.Close()
		hello := message{
			Type:      msgHello,
			DeviceID:  clientIdent.DeviceID(),
			PublicKey: clientIdent.PublicKeyBase64(),
			Nonce:     base64.StdEncoding.EncodeToString([]byte("nonce")),
			Signature: base64.StdEncoding.EncodeToString([]byte("tampered")),
		}
		_ = writeMessage(clientConn, hello)
	}()

	if _, err := Server(serverConn, serverIdent); err == nil {
		t.Fatal("expected server to reject tampered hello signature")
	}
}

func TestNonceBinding(t *testing.T) {
	clientIdent := newIdentity(t)
	serverIdent := newIdentity(t)
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	nonce := base64.StdEncoding.EncodeToString([]byte("original-nonce"))
	hello := message{
		Type:      msgHello,
		DeviceID:  clientIdent.DeviceID(),
		PublicKey: clientIdent.PublicKeyBase64(),
		Nonce:     base64.StdEncoding.EncodeToString([]byte("replayed-nonce")),
		Signature: sign(clientIdent, nonce, clientIdent.DeviceID(), serverIdent.DeviceID(), dirHello, clientIdent.PublicKeyBase64()),
	}
	go func() {
		defer clientConn.Close()
		_ = writeMessage(clientConn, hello)
	}()

	if _, err := Server(serverConn, serverIdent); err == nil {
		t.Fatal("expected server to reject signature bound to a different nonce")
	}
}

func TestInvalidDeviceID(t *testing.T) {
	clientIdent := newIdentity(t)
	serverIdent := newIdentity(t)
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	go func() {
		defer clientConn.Close()
		hello := message{
			Type:      msgHello,
			DeviceID:  "NOT-A-NOA-DEVICE-ID",
			PublicKey: clientIdent.PublicKeyBase64(),
			Nonce:     base64.StdEncoding.EncodeToString([]byte("nonce")),
			Signature: base64.StdEncoding.EncodeToString([]byte("signature")),
		}
		_ = writeMessage(clientConn, hello)
	}()

	if _, err := Server(serverConn, serverIdent); err == nil {
		t.Fatal("expected server to reject invalid device id")
	}
}

func TestFrameLimit(t *testing.T) {
	clientConn, serverConn := net.Pipe()
	defer clientConn.Close()
	defer serverConn.Close()

	tooLarge := message{Signature: string(make([]byte, maxFrameSize+1))}
	if err := writeMessage(clientConn, tooLarge); err == nil {
		t.Fatal("expected oversized frame to be rejected")
	}

	go func() {
		defer serverConn.Close()
		var header [4]byte
		header[0], header[1], header[2], header[3] = 0xFF, 0xFF, 0xFF, 0xFF
		_, _ = serverConn.Write(header[:])
	}()
	if err := readMessage(clientConn, &message{}); err == nil {
		t.Fatal("expected oversized incoming frame to be rejected")
	}
}
