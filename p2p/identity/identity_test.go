package identity

import (
	"crypto/ed25519"
	"crypto/rand"
	"testing"
)

func TestDeviceIDRoundTrip(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := DeviceIDFromPublicKey(pub)
	raw, err := DeviceIDBytes(id)
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) != 32 {
		t.Fatalf("unexpected device id bytes: %d", len(raw))
	}
}

func TestDeviceIDRejectsTamper(t *testing.T) {
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	id := []byte(DeviceIDFromPublicKey(pub))
	if id[len(id)-1] == 'A' {
		id[len(id)-1] = 'B'
	} else {
		id[len(id)-1] = 'A'
	}
	if _, err := DeviceIDBytes(string(id)); err == nil {
		t.Fatal("expected tampered device id to fail")
	}
}

func TestLoadOrCreateStable(t *testing.T) {
	dir := t.TempDir()
	first, err := LoadOrCreate(dir)
	if err != nil {
		t.Fatal(err)
	}
	second, err := LoadOrCreate(dir)
	if err != nil {
		t.Fatal(err)
	}
	if first.DeviceID() != second.DeviceID() {
		t.Fatal("device id is not stable")
	}
}
