package linkauth

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"time"

	"noaHandler/p2p/identity"
)

const (
	maxFrameSize     = 16 * 1024
	handshakeTimeout = 5 * time.Second

	msgHello    = "hello"
	msgHelloAck = "hello_ack"
	msgAck      = "ack"

	dirHello    = "c2s:hello"
	dirHelloAck = "s2c:hello_ack"
	dirAck      = "c2s:ack"
)

type message struct {
	Type      string `json:"type"`
	DeviceID  string `json:"deviceId,omitempty"`
	PublicKey string `json:"publicKey,omitempty"`
	Nonce     string `json:"nonce,omitempty"`
	Signature string `json:"signature,omitempty"`
}

func Client(conn net.Conn, ident *identity.Identity, expectedPeerID string) (string, error) {
	if conn == nil {
		return "", errors.New("nil connection")
	}
	if ident == nil {
		return "", errors.New("nil identity")
	}
	if _, err := identity.DeviceIDBytes(expectedPeerID); err != nil {
		return "", fmt.Errorf("invalid expected peer id: %w", err)
	}

	nonceRaw := make([]byte, 32)
	if _, err := rand.Read(nonceRaw); err != nil {
		return "", fmt.Errorf("generate nonce: %w", err)
	}
	nonce := base64.StdEncoding.EncodeToString(nonceRaw)
	localID := ident.DeviceID()
	publicKey := ident.PublicKeyBase64()

	hello := message{
		Type:      msgHello,
		DeviceID:  localID,
		PublicKey: publicKey,
		Nonce:     nonce,
		Signature: sign(ident, nonce, localID, expectedPeerID, dirHello, publicKey),
	}
	if err := writeMessage(conn, hello); err != nil {
		return "", fmt.Errorf("send hello: %w", err)
	}

	var ack message
	if err := readMessage(conn, &ack); err != nil {
		return "", fmt.Errorf("read hello_ack: %w", err)
	}
	if ack.Type != msgHelloAck {
		return "", fmt.Errorf("unexpected message type: %q", ack.Type)
	}
	if ack.Nonce != nonce {
		return "", errors.New("hello_ack nonce mismatch")
	}
	if ack.DeviceID != expectedPeerID {
		return "", errors.New("peer device id mismatch")
	}
	if err := verifyPeer(ack.PublicKey, ack.DeviceID, ack.Signature, nonce, expectedPeerID, localID, dirHelloAck); err != nil {
		return "", fmt.Errorf("verify hello_ack: %w", err)
	}

	final := message{
		Type:      msgAck,
		Signature: sign(ident, nonce, localID, expectedPeerID, dirAck, publicKey),
	}
	if err := writeMessage(conn, final); err != nil {
		return "", fmt.Errorf("send ack: %w", err)
	}
	return expectedPeerID, nil
}

func Server(conn net.Conn, ident *identity.Identity) (string, error) {
	if conn == nil {
		return "", errors.New("nil connection")
	}
	if ident == nil {
		return "", errors.New("nil identity")
	}
	localID := ident.DeviceID()

	var hello message
	if err := readMessage(conn, &hello); err != nil {
		return "", fmt.Errorf("read hello: %w", err)
	}
	if hello.Type != msgHello {
		return "", fmt.Errorf("unexpected message type: %q", hello.Type)
	}
	if _, err := identity.DeviceIDBytes(hello.DeviceID); err != nil {
		return "", fmt.Errorf("invalid peer device id: %w", err)
	}
	if err := verifyPeer(hello.PublicKey, hello.DeviceID, hello.Signature, hello.Nonce, hello.DeviceID, localID, dirHello); err != nil {
		return "", fmt.Errorf("verify hello: %w", err)
	}

	publicKey := ident.PublicKeyBase64()
	ack := message{
		Type:      msgHelloAck,
		DeviceID:  localID,
		PublicKey: publicKey,
		Nonce:     hello.Nonce,
		Signature: sign(ident, hello.Nonce, localID, hello.DeviceID, dirHelloAck, publicKey),
	}
	if err := writeMessage(conn, ack); err != nil {
		return "", fmt.Errorf("send hello_ack: %w", err)
	}

	var final message
	if err := readMessage(conn, &final); err != nil {
		return "", fmt.Errorf("read ack: %w", err)
	}
	if final.Type != msgAck {
		return "", fmt.Errorf("unexpected message type: %q", final.Type)
	}
	if err := verifyPeer(hello.PublicKey, hello.DeviceID, final.Signature, hello.Nonce, hello.DeviceID, localID, dirAck); err != nil {
		return "", fmt.Errorf("verify ack: %w", err)
	}
	return hello.DeviceID, nil
}

func sign(ident *identity.Identity, nonce, localID, remoteID, direction, publicKey string) string {
	return base64.StdEncoding.EncodeToString(ident.SignBytes(signPayload(nonce, localID, remoteID, direction, publicKey)))
}

func verifyPeer(publicKey, deviceID, signature, nonce, localID, remoteID, direction string) error {
	pub, err := identity.ParsePublicKey(publicKey)
	if err != nil {
		return fmt.Errorf("parse public key: %w", err)
	}
	if identity.DeviceIDFromPublicKey(pub) != deviceID {
		return errors.New("public key and device id mismatch")
	}
	if _, err := identity.DeviceIDBytes(deviceID); err != nil {
		return fmt.Errorf("invalid device id: %w", err)
	}
	raw, err := base64.StdEncoding.DecodeString(signature)
	if err != nil {
		return fmt.Errorf("decode signature: %w", err)
	}
	return identity.VerifyBytes(pub, signPayload(nonce, localID, remoteID, direction, publicKey), raw)
}

func signPayload(nonce, localID, remoteID, direction, publicKey string) []byte {
	var b bytes.Buffer
	b.WriteString("noa-p2p-linkauth-v1")
	for _, field := range []string{nonce, localID, remoteID, direction, publicKey} {
		var size [4]byte
		binary.BigEndian.PutUint32(size[:], uint32(len(field)))
		b.Write(size[:])
		b.WriteString(field)
	}
	return b.Bytes()
}

func writeMessage(conn net.Conn, msg message) error {
	payload, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	if len(payload) == 0 || len(payload) > maxFrameSize {
		return fmt.Errorf("frame too large: %d", len(payload))
	}
	buf := make([]byte, 4, 4+len(payload))
	binary.BigEndian.PutUint32(buf[:4], uint32(len(payload)))
	buf = append(buf, payload...)
	if err := conn.SetDeadline(time.Now().Add(handshakeTimeout)); err != nil {
		return err
	}
	if _, err := conn.Write(buf); err != nil {
		return err
	}
	return conn.SetDeadline(time.Time{})
}

func readMessage(conn net.Conn, msg *message) error {
	if err := conn.SetDeadline(time.Now().Add(handshakeTimeout)); err != nil {
		return err
	}
	var header [4]byte
	if _, err := io.ReadFull(conn, header[:]); err != nil {
		return err
	}
	size := binary.BigEndian.Uint32(header[:])
	if size == 0 || size > maxFrameSize {
		return fmt.Errorf("invalid frame length: %d", size)
	}
	payload := make([]byte, size)
	if _, err := io.ReadFull(conn, payload); err != nil {
		return err
	}
	if err := conn.SetDeadline(time.Time{}); err != nil {
		return err
	}
	return json.Unmarshal(payload, msg)
}
