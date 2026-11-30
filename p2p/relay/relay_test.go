package relay

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"testing"

	"noaHandler/p2p/identity"
)

func testSessions(t *testing.T, sessionID string) (*Session, *Session) {
	t.Helper()
	initiatorKey, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	responderKey, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	initiator, err := NewInitiator(sessionID, initiatorKey, responderKey.PublicBytes())
	if err != nil {
		t.Fatal(err)
	}
	responder, err := NewResponder(sessionID, responderKey, initiatorKey.PublicBytes())
	if err != nil {
		t.Fatal(err)
	}
	return initiator, responder
}

func TestSessionRoundTrip(t *testing.T) {
	initiator, responder := testSessions(t, "0123456789abcdef0123456789abcdef")
	messages := [][]byte{
		[]byte("hello"),
		[]byte(""),
		bytes.Repeat([]byte{0x5a}, 32*1024),
	}
	for _, msg := range messages {
		sealed, err := initiator.Seal(msg)
		if err != nil {
			t.Fatal(err)
		}
		opened, err := responder.Open(sealed)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(opened, msg) {
			t.Fatalf("plaintext mismatch: got %d bytes want %d", len(opened), len(msg))
		}
	}
	for _, msg := range messages {
		sealed, err := responder.Seal(msg)
		if err != nil {
			t.Fatal(err)
		}
		opened, err := initiator.Open(sealed)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(opened, msg) {
			t.Fatalf("plaintext mismatch: got %d bytes want %d", len(opened), len(msg))
		}
	}
}

func TestSessionSeparatesSessions(t *testing.T) {
	initiatorA, responderA := testSessions(t, "session-a")
	initiatorB, responderB := testSessions(t, "session-b")
	sealed, err := initiatorA.Seal([]byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := responderB.Open(sealed); err == nil {
		t.Fatal("cross-session ciphertext accepted")
	}
	if _, err := responderA.Open(sealed); err != nil {
		t.Fatal(err)
	}
	if _, err := initiatorB.Open(sealed); err == nil {
		t.Fatal("wrong role accepted ciphertext")
	}
}

func TestSessionRejectsReplay(t *testing.T) {
	initiator, responder := testSessions(t, "replay-session")
	first, err := initiator.Seal([]byte("first"))
	if err != nil {
		t.Fatal(err)
	}
	second, err := initiator.Seal([]byte("second"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := responder.Open(second); err != nil {
		t.Fatal(err)
	}
	if _, err := responder.Open(first); !errors.Is(err, ErrReplay) {
		t.Fatalf("expected replay error, got %v", err)
	}
	if _, err := responder.Open(second); !errors.Is(err, ErrReplay) {
		t.Fatalf("expected replay error, got %v", err)
	}
}

func TestSessionRejectsTamperedCiphertext(t *testing.T) {
	initiator, responder := testSessions(t, "tamper-session")
	sealed, err := initiator.Seal([]byte("integrity"))
	if err != nil {
		t.Fatal(err)
	}
	sealed[len(sealed)-1] ^= 0xff
	if _, err := responder.Open(sealed); err == nil {
		t.Fatal("tampered ciphertext accepted")
	}
}

func TestSessionPlaintextLimit(t *testing.T) {
	initiator, _ := testSessions(t, "limit-session")
	if _, err := initiator.Seal(make([]byte, initiator.MaxPlaintext()+1)); err == nil {
		t.Fatal("oversized plaintext accepted")
	}
	sealed, err := initiator.Seal(make([]byte, initiator.MaxPlaintext()))
	if err != nil {
		t.Fatal(err)
	}
	if len(sealed) != initiator.MaxCiphertext() {
		t.Fatalf("ciphertext size %d, want %d", len(sealed), initiator.MaxCiphertext())
	}
	frame, err := EncodeFrame(FrameTypeData, "limit-session", sealed)
	if err != nil {
		t.Fatal(err)
	}
	if len(frame) > FrameLimit {
		t.Fatalf("frame exceeds limit: %d", len(frame))
	}
}

func TestFrameEncodeDecode(t *testing.T) {
	payload := []byte{1, 2, 3, 4, 5}
	encoded, err := EncodeFrame(FrameTypeData, "session-xyz", payload)
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := DecodeFrame(encoded)
	if err != nil {
		t.Fatal(err)
	}
	if decoded.Type != FrameTypeData || decoded.SessionID != "session-xyz" || !bytes.Equal(decoded.Payload, payload) {
		t.Fatalf("unexpected frame: %+v", decoded)
	}
}

func TestFrameRejectsInvalid(t *testing.T) {
	if _, err := EncodeFrame(FrameTypeData, "", nil); err == nil {
		t.Fatal("empty session id accepted")
	}
	if _, err := EncodeFrame(FrameTypeData, "s", make([]byte, FrameLimit)); err == nil {
		t.Fatal("oversized frame accepted")
	}
	if _, err := DecodeFrame([]byte{1, 2, 3}); err == nil {
		t.Fatal("short frame accepted")
	}
	encoded, err := EncodeFrame(FrameTypeClose, "sid", nil)
	if err != nil {
		t.Fatal(err)
	}
	encoded[0] ^= 0xff
	if _, err := DecodeFrame(encoded); err == nil {
		t.Fatal("bad magic accepted")
	}
}

func TestSignPayloadBinding(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	ident, err := identity.FromPrivateKey(priv, pub)
	if err != nil {
		t.Fatal(err)
	}
	ephemeral, err := GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	key := ephemeral.PublicBytes()
	payload := SignPayload("session-1", RoleInitiator, key)
	sig := ident.SignBytes(payload)
	if err := identity.VerifyBytes(pub, payload, sig); err != nil {
		t.Fatal(err)
	}
	if err := identity.VerifyBytes(pub, SignPayload("session-2", RoleInitiator, key), sig); err == nil {
		t.Fatal("signature bound to wrong session accepted")
	}
	if err := identity.VerifyBytes(pub, SignPayload("session-1", RoleResponder, key), sig); err == nil {
		t.Fatal("signature bound to wrong role accepted")
	}
	decoded, err := base64.StdEncoding.DecodeString(base64.StdEncoding.EncodeToString(sig))
	if err != nil {
		t.Fatal(err)
	}
	if err := identity.VerifyBytes(pub, payload, decoded); err != nil {
		t.Fatal(err)
	}
}
