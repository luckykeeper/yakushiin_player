package core

import (
	"bytes"
	"errors"
	"io"
	"os"
	"sync"
	"testing"
	"time"

	"noaHandler/p2p/relay"
)

func testRelayCrypt(t *testing.T, sessionID string) (*relay.Session, *relay.Session) {
	t.Helper()
	initiatorKey, err := relay.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	responderKey, err := relay.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	initiator, err := relay.NewInitiator(sessionID, initiatorKey, responderKey.PublicBytes())
	if err != nil {
		t.Fatal(err)
	}
	responder, err := relay.NewResponder(sessionID, responderKey, initiatorKey.PublicBytes())
	if err != nil {
		t.Fatal(err)
	}
	return initiator, responder
}

func TestRelayConnStreamWithChunking(t *testing.T) {
	sessionID := "stream-session"
	initiator, responder := testRelayCrypt(t, sessionID)
	var mu sync.Mutex
	var frames [][]byte
	write := newRelayConn(sessionID, "peer", func(data []byte) error {
		mu.Lock()
		frames = append(frames, append([]byte(nil), data...))
		mu.Unlock()
		return nil
	})
	write.secret.Store(initiator)
	read := newRelayConn(sessionID, "peer", func([]byte) error { return nil })
	read.secret.Store(responder)

	payload := bytes.Repeat([]byte{0x37}, initiator.MaxPlaintext()*2+123)
	n, err := write.Write(payload)
	if err != nil || n != len(payload) {
		t.Fatalf("write = %d, %v; want %d", n, err, len(payload))
	}
	mu.Lock()
	captured := append([][]byte(nil), frames...)
	mu.Unlock()
	if len(captured) != 3 {
		t.Fatalf("frame count = %d, want 3", len(captured))
	}
	for _, data := range captured {
		frame, err := relay.DecodeFrame(data)
		if err != nil {
			t.Fatal(err)
		}
		if frame.Type != relay.FrameTypeData || frame.SessionID != sessionID {
			t.Fatalf("unexpected frame: %+v", frame)
		}
		plain, err := responder.Open(frame.Payload)
		if err != nil {
			t.Fatal(err)
		}
		read.deliver(plain)
	}
	got := make([]byte, len(payload))
	if _, err := io.ReadFull(read, got); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatal("stream mismatch")
	}
}

func TestRelayConnCloseFrame(t *testing.T) {
	var frames [][]byte
	conn := newRelayConn("close-session", "peer", func(data []byte) error {
		frames = append(frames, append([]byte(nil), data...))
		return nil
	})
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if len(frames) != 1 {
		t.Fatalf("frame count = %d, want 1", len(frames))
	}
	frame, err := relay.DecodeFrame(frames[0])
	if err != nil {
		t.Fatal(err)
	}
	if frame.Type != relay.FrameTypeClose || frame.SessionID != "close-session" {
		t.Fatalf("unexpected close frame: %+v", frame)
	}
	if _, err := conn.Write([]byte("data")); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("expected closed pipe error, got %v", err)
	}
	if _, err := conn.Read(make([]byte, 1)); !errors.Is(err, io.EOF) {
		t.Fatalf("expected EOF, got %v", err)
	}
}

func TestRelayConnReadDeadline(t *testing.T) {
	conn := newRelayConn("deadline-session", "peer", func([]byte) error { return nil })
	if err := conn.SetDeadline(time.Now().Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Read(make([]byte, 1)); !errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("expected deadline error, got %v", err)
	}
}
