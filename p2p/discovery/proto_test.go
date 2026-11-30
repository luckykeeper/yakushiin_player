package discovery

import "testing"

func TestAnnounceRoundTrip(t *testing.T) {
	in := Announce{
		DeviceID:        "ABCDEFGH-IJKLMNO-PQRSTUV-WXYZ123-4567890-ABCDEFG-HIJKLMN",
		Name:            "win-test",
		Addresses:       []string{"tcp://192.168.1.2:22000", "quic://192.168.1.2:22000"},
		InstanceID:      123456,
		ProtocolVersion: 2,
	}
	out, err := Deframe(Enframe(in))
	if err != nil {
		t.Fatal(err)
	}
	if out.DeviceID != in.DeviceID || out.Name != in.Name || out.InstanceID != in.InstanceID || out.ProtocolVersion != in.ProtocolVersion {
		t.Fatalf("round trip mismatch: %+v", out)
	}
	if len(out.Addresses) != 2 || out.Addresses[0] != in.Addresses[0] {
		t.Fatalf("addresses mismatch: %+v", out.Addresses)
	}
}
