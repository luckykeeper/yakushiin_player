package file

import (
	"crypto/md5"
	"encoding/hex"
	"net"
	"os"
	"path/filepath"
	"testing"

	"noaHandler/p2p/session"
)

func TestServeAndRequestFile(t *testing.T) {
	dir := t.TempDir()
	content := make([]byte, 40*1024+7)
	for i := range content {
		content[i] = byte(i % 251)
	}
	source := filepath.Join(dir, "source.bin")
	if err := os.WriteFile(source, content, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := md5.Sum(content)
	fileMD5 := hex.EncodeToString(sum[:])

	serverSide, clientSide := net.Pipe()
	serverService := NewService("test-token", "device-A")
	serverService.SetFiles(map[string]string{fileMD5: source})
	go func() {
		_ = serverService.Serve(session.NewConnection(serverSide, serverSide, serverSide.Close), nil)
	}()

	destDir := filepath.Join(dir, "received")
	clientService := NewService("test-token", "device-B")
	gotPath, err := clientService.Request(session.NewConnection(clientSide, clientSide, clientSide.Close), fileMD5, destDir, StreamChunkSize)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(gotPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(content) {
		t.Fatalf("文件内容不一致: got %d bytes", len(got))
	}
}

func TestServeKeepsConnectionForMultipleFiles(t *testing.T) {
	dir := t.TempDir()
	contentA := []byte("file-a")
	contentB := []byte("file-b-b-b")
	files := make(map[string]string)
	for name, content := range map[string][]byte{"a": contentA, "b": contentB} {
		sum := md5.Sum(content)
		hash := hex.EncodeToString(sum[:])
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, content, 0o644); err != nil {
			t.Fatal(err)
		}
		files[hash] = path
	}
	serverSide, clientSide := net.Pipe()
	serverService := NewService("test-token", "device-A")
	serverService.SetFiles(files)
	go func() {
		_ = serverService.Serve(session.NewConnection(serverSide, serverSide, serverSide.Close), nil)
	}()
	clientService := NewService("test-token", "device-B")
	clientConn := session.NewConnection(clientSide, clientSide, clientSide.Close)
	for _, content := range [][]byte{contentA, contentB} {
		sum := md5.Sum(content)
		hash := hex.EncodeToString(sum[:])
		path, err := clientService.Request(clientConn, hash, dir, StreamChunkSize)
		if err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != string(content) {
			t.Fatalf("文件内容不一致: got %q want %q", got, content)
		}
	}
}

func TestRequestRejectsWrongToken(t *testing.T) {
	dir := t.TempDir()
	content := []byte("hello")
	source := filepath.Join(dir, "source")
	if err := os.WriteFile(source, content, 0o644); err != nil {
		t.Fatal(err)
	}
	sum := md5.Sum(content)
	fileMD5 := hex.EncodeToString(sum[:])
	serverSide, clientSide := net.Pipe()
	go func() {
		service := NewService("server-token", "A")
		service.SetFiles(map[string]string{fileMD5: source})
		_ = service.Serve(session.NewConnection(serverSide, serverSide, serverSide.Close), nil)
	}()
	clientService := NewService("wrong-token", "B")
	if _, err := clientService.Request(session.NewConnection(clientSide, clientSide, clientSide.Close), fileMD5, dir, StreamChunkSize); err == nil {
		t.Fatal("错误 token 应认证失败")
	}
}
