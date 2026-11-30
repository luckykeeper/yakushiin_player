package quic

import (
	"context"
	"crypto/ed25519"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	quicgo "github.com/quic-go/quic-go"

	"noaHandler/p2p/identity"
)

const (
	alpn        = "noa-p2p-quic-v2"
	dialTimeout = 10 * time.Second
	idleTimeout = 30 * time.Second
	keepAlive   = 15 * time.Second
	maxStreams  = 8
)

type Listener struct {
	listener *quicgo.Listener
	closeCtx context.Context
	cancel   context.CancelFunc
	once     sync.Once
	closeErr error
}

func Listen(port int, ident *identity.Identity) (*Listener, error) {
	if ident == nil {
		return nil, errors.New("quic: nil identity")
	}
	tlsConf, err := serverTLSConfig(ident)
	if err != nil {
		return nil, err
	}
	ln, err := quicgo.ListenAddr(fmt.Sprintf("0.0.0.0:%d", port), tlsConf, quicConfig())
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Listener{listener: ln, closeCtx: ctx, cancel: cancel}, nil
}

func (l *Listener) Accept(ctx context.Context) (net.Conn, error) {
	acceptCtx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(l.closeCtx, cancel)
	defer stop()
	defer cancel()

	conn, err := l.listener.Accept(acceptCtx)
	if err != nil {
		return nil, err
	}
	stream, err := conn.AcceptStream(acceptCtx)
	if err != nil {
		_ = conn.CloseWithError(0, "")
		return nil, err
	}
	return newStreamConn(stream, conn), nil
}

func (l *Listener) Addr() net.Addr {
	return l.listener.Addr()
}

func (l *Listener) Close() error {
	l.once.Do(func() {
		l.cancel()
		l.closeErr = l.listener.Close()
	})
	return l.closeErr
}

func Dial(ctx context.Context, address string, ident *identity.Identity) (net.Conn, error) {
	if ident == nil {
		return nil, errors.New("quic: nil identity")
	}
	if _, err := net.ResolveUDPAddr("udp", address); err != nil {
		return nil, err
	}
	dialCtx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()

	cert, err := ident.TLSCertificate()
	if err != nil {
		return nil, err
	}
	tlsConf := &tls.Config{
		Certificates:          []tls.Certificate{cert},
		NextProtos:            []string{alpn},
		InsecureSkipVerify:    true,
		VerifyPeerCertificate: verifyPeerCertificate,
	}
	conn, err := quicgo.DialAddr(dialCtx, address, tlsConf, quicConfig())
	if err != nil {
		return nil, err
	}
	stream, err := conn.OpenStreamSync(dialCtx)
	if err != nil {
		_ = conn.CloseWithError(0, "")
		return nil, err
	}
	return newStreamConn(stream, conn), nil
}

func serverTLSConfig(ident *identity.Identity) (*tls.Config, error) {
	cert, err := ident.TLSCertificate()
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		Certificates:          []tls.Certificate{cert},
		NextProtos:            []string{alpn},
		ClientAuth:            tls.RequireAnyClientCert,
		InsecureSkipVerify:    true,
		VerifyPeerCertificate: verifyPeerCertificate,
	}, nil
}

func quicConfig() *quicgo.Config {
	return &quicgo.Config{
		HandshakeIdleTimeout: dialTimeout,
		MaxIdleTimeout:       idleTimeout,
		KeepAlivePeriod:      keepAlive,
		MaxIncomingStreams:   maxStreams,
	}
}

func verifyPeerCertificate(rawCerts [][]byte, _ [][]*x509.Certificate) error {
	if len(rawCerts) == 0 {
		return errors.New("quic: peer certificate missing")
	}
	cert, err := x509.ParseCertificate(rawCerts[0])
	if err != nil {
		return fmt.Errorf("quic: parse peer certificate: %w", err)
	}
	pub, ok := cert.PublicKey.(ed25519.PublicKey)
	if !ok {
		return errors.New("quic: peer certificate public key is not ed25519")
	}
	deviceID := identity.DeviceIDFromPublicKey(pub)
	if _, err := identity.DeviceIDBytes(deviceID); err != nil {
		return fmt.Errorf("quic: invalid peer device id: %w", err)
	}
	return nil
}

type streamConn struct {
	stream    *quicgo.Stream
	conn      *quicgo.Conn
	local     net.Addr
	remote    net.Addr
	closeOnce sync.Once
	closeErr  error
}

func newStreamConn(stream *quicgo.Stream, conn *quicgo.Conn) net.Conn {
	return &streamConn{
		stream: stream,
		conn:   conn,
		local:  conn.LocalAddr(),
		remote: conn.RemoteAddr(),
	}
}

func (c *streamConn) Read(p []byte) (int, error) {
	return c.stream.Read(p)
}

func (c *streamConn) Write(p []byte) (int, error) {
	return c.stream.Write(p)
}

func (c *streamConn) Close() error {
	c.closeOnce.Do(func() {
		_ = c.stream.Close()
		c.closeErr = c.conn.CloseWithError(0, "")
	})
	return c.closeErr
}

func (c *streamConn) LocalAddr() net.Addr {
	return c.local
}

func (c *streamConn) RemoteAddr() net.Addr {
	return c.remote
}

func (c *streamConn) SetDeadline(t time.Time) error {
	return c.stream.SetDeadline(t)
}

func (c *streamConn) SetReadDeadline(t time.Time) error {
	return c.stream.SetReadDeadline(t)
}

func (c *streamConn) SetWriteDeadline(t time.Time) error {
	return c.stream.SetWriteDeadline(t)
}
