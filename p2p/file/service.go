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

	"noaHandler/p2p/framing"
	"noaHandler/p2p/protocol"
	"noaHandler/p2p/session"
)

// ChunkSize 是 UDP 打洞链路的分块大小（受数据报 MTU 限制，保持小值）。
// TCP/QUIC/relay 是流，使用 StreamChunkSize 大块以减少往返次数。
const (
	ChunkSize       = 16 * 1024
	StreamChunkSize = 512 * 1024
	// PipelineWindow 是流水线窗口：一次在途的请求数，重叠多块 RTT。
	PipelineWindow = 8
)

// Service 在 ICE 直连上提供/请求 MD5 文件
type Service struct {
	token    string
	deviceID string
	mu       sync.RWMutex
	allowed  map[string]string
	// progress 记录当前正在接收的文件进度，供 UI 轮询显示
	progressMu sync.RWMutex
	progress   RequestProgress
}

// RequestProgress 是一次文件接收的进度快照
type RequestProgress struct {
	MD5      string `json:"md5"`
	Received int64  `json:"received"`
	Total    int64  `json:"total"`
}

// Progress 返回当前接收进度（无接收时为 Total=0）
func (s *Service) Progress() RequestProgress {
	s.progressMu.RLock()
	defer s.progressMu.RUnlock()
	return s.progress
}

func (s *Service) setProgress(p RequestProgress) {
	s.progressMu.Lock()
	s.progress = p
	s.progressMu.Unlock()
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
			// 上限以帧协议为准，不再硬限制为 UDP 的小块；流链路可用大块。
			if length > framing.MaxFrameSize {
				length = framing.MaxFrameSize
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

// Request 从对端请求文件，校验 MD5 后原子落入 destDir/<md5>。
// chunkSize 为本链路分块大小：流链路用大块、UDP 打洞用小块。
// 使用流水线：一次在途 PipelineWindow 个请求，重叠多块 RTT，显著提升大文件吞吐。
func (s *Service) Request(conn *session.Connection, fileMD5, destDir string, chunkSize int) (string, error) {
	if chunkSize <= 0 {
		chunkSize = StreamChunkSize
	}
	if chunkSize > StreamChunkSize {
		chunkSize = StreamChunkSize
	}
	// 大文件（几百 MB）传输可能持续数分钟，给足 deadline 并按批刷新。
	_ = conn.SetDeadline(time.Now().Add(10 * time.Minute))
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
	committed := false
	defer func() {
		_ = tmp.Close()
		if !committed {
			_ = os.Remove(tmpPath)
		}
	}()

	hash := md5.New()
	totalSize := int64(-1)
	var offset int64
	// 开始接收：初始化进度
	s.setProgress(RequestProgress{MD5: fileMD5, Received: 0, Total: 0})
	defer func() { s.setProgress(RequestProgress{}) }()
	for totalSize < 0 || offset < totalSize {
		// 一批在途请求数；首批只发 1 个以先获知 totalSize 并预分配。
		window := PipelineWindow
		if totalSize < 0 {
			window = 1
		}
		type pending struct {
			offset int64
			length int64
		}
		batch := make([]pending, 0, window)
		for i := 0; i < window; i++ {
			reqOff := offset + int64(i)*int64(chunkSize)
			if totalSize >= 0 && reqOff >= totalSize {
				break
			}
			length := int64(chunkSize)
			if totalSize >= 0 && reqOff+length > totalSize {
				length = totalSize - reqOff
			}
			if err := conn.Send(protocol.FileRequest{
				Type: protocol.TypeFileRequest, MD5: fileMD5, Offset: reqOff, Length: length,
			}, nil); err != nil {
				return "", err
			}
			batch = append(batch, pending{offset: reqOff, length: length})
		}
		if len(batch) == 0 {
			break
		}
		// 每批刷新 deadline；对端按请求顺序响应，逐帧读取并写入对应 offset。
		_ = conn.SetDeadline(time.Now().Add(10 * time.Minute))
		for _, p := range batch {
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
			if resp.MD5 != fileMD5 || resp.Offset != p.offset || int64(len(frame.Payload)) != resp.Length {
				return "", fmt.Errorf("文件响应不一致: want offset=%d len=%d got offset=%d len=%d", p.offset, p.length, resp.Offset, resp.Length)
			}
			if resp.Length <= 0 || resp.Length > int64(framing.MaxFrameSize) {
				return "", fmt.Errorf("对端返回非法分片大小: %d", resp.Length)
			}
			if totalSize < 0 {
				totalSize = resp.TotalSize
				if totalSize < 0 || totalSize > 4*1024*1024*1024 {
					return "", fmt.Errorf("文件大小非法: %d", totalSize)
				}
				if err := tmp.Truncate(totalSize); err != nil {
					return "", err
				}
			}
			if _, err := tmp.WriteAt(frame.Payload, resp.Offset); err != nil {
				return "", err
			}
			if _, err := hash.Write(frame.Payload); err != nil {
				return "", err
			}
			offset = resp.Offset + resp.Length
			s.setProgress(RequestProgress{MD5: fileMD5, Received: offset, Total: totalSize})
		}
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
	committed = true
	return finalPath, nil
}

// RequestLegacy 使用 UDP 链路的小分块（兼容旧调用）。
func (s *Service) RequestLegacy(conn *session.Connection, fileMD5, destDir string) (string, error) {
	return s.Request(conn, fileMD5, destDir, ChunkSize)
}
