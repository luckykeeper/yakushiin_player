package file

import (
	"crypto/md5"
	"encoding/hex"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"noaHandler/p2p/session"
)

// 用真实 localhost TCP socket 测试流水线，内核缓冲行为接近生产链路
// （net.Pipe 无缓冲会导致流水线批量发送死锁，不能用于此测试）。
func TestPipelineLargeFileOverTCP(t *testing.T) {
	const size = 4 * 1024 * 1024 // 4MB
	content := make([]byte, size)
	for i := range content {
		content[i] = byte(i % 251)
	}
	dir := t.TempDir()
	source := filepath.Join(dir, "source.bin")
	if err := os.WriteFile(source, content, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := md5.Sum(content)
	fileMD5 := hex.EncodeToString(sum[:])

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	serverService := NewService("tok", "A")
	serverService.SetFiles(map[string]string{fileMD5: source})
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = serverService.Serve(session.NewConnection(conn, conn, conn.Close), nil)
	}()

	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))

	dest := filepath.Join(dir, "received")
	clientService := NewService("tok", "B")
	cconn := session.NewConnection(conn, conn, conn.Close)
	path, err := clientService.Request(cconn, fileMD5, dest, StreamChunkSize)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != size {
		t.Fatalf("size=%d want %d", len(got), size)
	}
	gotSum := md5.Sum(got)
	if hex.EncodeToString(gotSum[:]) != fileMD5 {
		t.Fatal("md5 mismatch (pipeline ordering wrong)")
	}
}
