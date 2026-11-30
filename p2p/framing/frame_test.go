package framing

import (
	"bufio"
	"bytes"
	"encoding/json"
	"testing"
)

type testHeader struct {
	Type string `json:"type"`
	N    int    `json:"n"`
}

func TestFrameRoundTrip(t *testing.T) {
	var buf bytes.Buffer
	header := testHeader{Type: "x", N: 42}
	payload := []byte("hello")
	if err := WriteFrame(&buf, header, payload); err != nil {
		t.Fatal(err)
	}
	reader := bytes.NewReader(buf.Bytes())
	frame, err := ReadFrame(bufio.NewReader(reader))
	if err != nil {
		t.Fatal(err)
	}
	var got testHeader
	if err := json.Unmarshal(frame.Header, &got); err != nil {
		t.Fatal(err)
	}
	if got != header || !bytes.Equal(frame.Payload, payload) {
		t.Fatalf("frame mismatch: header=%+v payload=%q", got, frame.Payload)
	}
}
