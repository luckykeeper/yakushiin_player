package file

import (
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"noaHandler/p2p/protocol"
	"noaHandler/p2p/session"
)

// ChunkSize 取 16KiB，兼顾 UDP 数据报大小与 TCP 复用
const ChunkSize = 16 * 1024

// Service 在 ICE 直连上提供/请求 MD5 文件
type Service struct {
	token    string
	deviceID string
	mu       sync.RWMutex
	allowed  map[string]string
}

// NewService 创建文件服务；token 用于 HMAC 挑战，deviceID 仅用于响应标识
func NewService(token, deviceID string) *Service {
	return &Service{token: token, deviceID: deviceID, allowed: make(map[string]string)}
}

// SetFiles 设置允许对外提供的文件（MD5 -> 本地绝对路径）
func (s *Service) SetFiles(files map[string]string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.allowed = make(map[string]string, len(files))
	for md5, path := range files {
		if md5 != "" && path != "" {
			s.allowed[md5] = path
		}
	}
}

func mac(token, data string) string {
	h := hmac.New(sha256.New, []byte(token))
	_, _ = h.Write([]byte(data))
	return hex.EncodeToString(h.Sum(nil))
}

func randomNonce() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// Serve 处理入站文件请求（响应端）
func (s *Service) Serve(conn *session.Connection, onAuthenticated func(string)) (err error) {
	defer func() {
		if err != nil {
			_ = conn.Close()
		}
	}()
	_ = conn.SetDeadline(time.Now().Add(90 * time.Second))
	defer func() { _ = conn.SetDeadline(time.Time{}) }()
	for {
		nonce, err := randomNonce()
		if err != nil {
			return err
		}
		if err := conn.Send(protocol.AuthChallenge{Type: protocol.TypeAuthChallenge, Nonce: nonce}, nil); err != nil {
			return err
		}
		frame, err := conn.Receive()
		if err != nil {
			return err
		}
		var auth protocol.AuthResponse
		if err := json.Unmarshal(frame.Header, &auth); err != nil || auth.Type != protocol.TypeAuthResponse {
			return fmt.Errorf("认证响应格式错误")
		}
		if !hmac.Equal([]byte(auth.MAC), []byte(mac(s.token, nonce+auth.DeviceID))) {
			return fmt.Errorf("认证失败")
		}
		if onAuthenticated != nil {
			onAuthenticated(auth.DeviceID)
		}

		for {
			_ = conn.SetDeadline(time.Now().Add(60 * time.Second))
			frame, err := conn.Receive()
			if err != nil {
				return err
			}
			var req protocol.FileRequest
			if err := json.Unmarshal(frame.Header, &req); err != nil {
				return err
			}
			if req.Type == protocol.TypeFileClose {
				break
			}
			if req.Type != protocol.TypeFileRequest {
				return fmt.Errorf("未知文件请求类型: %s", req.Type)
			}
			s.mu.RLock()
			path, ok := s.allowed[req.MD5]
			s.mu.RUnlock()
			if !ok || path == "" {
				_ = conn.Send(protocol.FileResponse{Type: protocol.TypeFileResponse, MD5: req.MD5, StatusCode: 404, Message: "file not shared"}, nil)
				continue
			}
			file, err := os.Open(path)
			if err != nil {
				_ = conn.Send(protocol.FileResponse{Type: protocol.TypeFileResponse, MD5: req.MD5, StatusCode: 500, Message: err.Error()}, nil)
				continue
			}
			info, err := file.Stat()
			if err != nil {
				_ = file.Close()
				_ = conn.Send(protocol.FileResponse{Type: protocol.TypeFileResponse, MD5: req.MD5, StatusCode: 500, Message: err.Error()}, nil)
				continue
			}
			if req.Offset > info.Size() {
				req.Offset = info.Size()
			}
			length := req.Length
			if length <= 0 || req.Offset+length > info.Size() {
				length = info.Size() - req.Offset
			}
			if length > ChunkSize {
				length = ChunkSize
			}
			payload := make([]byte, length)
			_, err = file.ReadAt(payload, req.Offset)
			_ = file.Close()
			if err != nil && err != io.EOF {
				_ = conn.Send(protocol.FileResponse{Type: protocol.TypeFileResponse, MD5: req.MD5, StatusCode: 500, Message: err.Error()}, nil)
				continue
			}
			_ = conn.Send(protocol.FileResponse{
				Type: protocol.TypeFileResponse, MD5: req.MD5, Offset: req.Offset,
				Length: int64(len(payload)), TotalSize: info.Size(), StatusCode: 200,
			}, payload)
		}
	}
}

// Request 从对端请求文件，校验 MD5 后原子落入 destDir/<md5>
func (s *Service) Request(conn *session.Connection, fileMD5, destDir string) (string, error) {
	_ = conn.SetDeadline(time.Now().Add(90 * time.Second))
	defer func() { _ = conn.SetDeadline(time.Time{}) }()
	frame, err := conn.Receive()
	if err != nil {
		return "", err
	}
	var challenge protocol.AuthChallenge
	if err := json.Unmarshal(frame.Header, &challenge); err != nil || challenge.Type != protocol.TypeAuthChallenge {
		return "", fmt.Errorf("认证挑战格式错误")
	}
	if err := conn.Send(protocol.AuthResponse{
		Type: protocol.TypeAuthResponse, DeviceID: s.deviceID,
		MAC: mac(s.token, challenge.Nonce+s.deviceID),
	}, nil); err != nil {
		return "", err
	}

	if err := os.MkdirAll(destDir, 0o755); err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(destDir, ".noap2p-*")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
	}()

	hash := md5.New()
	totalSize := int64(-1)
	var offset int64
	for totalSize < 0 || offset < totalSize {
		_ = conn.SetDeadline(time.Now().Add(60 * time.Second))
		if err := conn.Send(protocol.FileRequest{
			Type: protocol.TypeFileRequest, MD5: fileMD5, Offset: offset, Length: ChunkSize,
		}, nil); err != nil {
			return "", err
		}
		frame, err := conn.Receive()
		if err != nil {
			return "", err
		}
		var resp protocol.FileResponse
		if err := json.Unmarshal(frame.Header, &resp); err != nil {
			return "", err
		}
		if resp.StatusCode != 200 {
			return "", fmt.Errorf("对端返回错误 %d: %s", resp.StatusCode, resp.Message)
		}
		if resp.MD5 != fileMD5 || resp.Offset != offset || int64(len(frame.Payload)) != resp.Length {
			return "", fmt.Errorf("文件响应不一致")
		}
		if resp.Length <= 0 || resp.Length > ChunkSize {
			return "", fmt.Errorf("对端返回非法分片大小: %d", resp.Length)
		}
		if totalSize < 0 {
			totalSize = resp.TotalSize
		}
		if totalSize > 2*1024*1024*1024 {
			return "", fmt.Errorf("文件过大")
		}
		if _, err := tmp.Write(frame.Payload); err != nil {
			return "", err
		}
		if _, err := hash.Write(frame.Payload); err != nil {
			return "", err
		}
		offset += resp.Length
	}
	if hex.EncodeToString(hash.Sum(nil)) != strings.ToLower(fileMD5) {
		return "", fmt.Errorf("文件 MD5 校验失败")
	}
	_ = conn.Send(protocol.FileRequest{Type: protocol.TypeFileClose, MD5: fileMD5}, nil)
	if err := tmp.Sync(); err != nil {
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	finalPath := filepath.Join(destDir, fileMD5)
	if err := os.Rename(tmpPath, finalPath); err != nil {
		return "", err
	}
	return finalPath, nil
}
