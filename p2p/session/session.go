package session

import (
	"bufio"
	"context"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	pionice "github.com/pion/ice/v4"
	"github.com/pion/logging"
	pionstun "github.com/pion/stun/v4"

	"noaHandler/p2p/protocol"
	stunlist "noaHandler/p2p/stun"
)

// SignalFunc 由上层（WSS 客户端）实现：把信令消息发给对端或 noaHandler。
type SignalFunc func(protocol.SignalMessage) error

// Session 封装一次 Pion ICE 打洞会话（UDP/TCP 候选，不含 WebRTC/SCTP/DTLS）。
type Session struct {
	deviceID    string
	peerID      string
	controlling bool
	signal      SignalFunc

	mu            sync.Mutex
	agent         *pionice.Agent
	conn          *pionice.Conn
	reader        *bufio.Reader
	writeMu       sync.Mutex
	remoteUfrag   string
	remotePwd     string
	remoteDone    chan struct{}
	closeOnce     sync.Once
	tcpMux        *pionice.TCPMuxDefault
	onConnected   func(*Connection)
	connectedOnce sync.Once
}

// New 创建 ICE 会话；controlling=true 的一方负责 Dial。
func New(deviceID, peerID string, controlling bool, signal SignalFunc) (*Session, error) {
	if deviceID == "" || peerID == "" || signal == nil {
		return nil, fmt.Errorf("deviceID/peerID/signal 不能为空")
	}
	uris := make([]*pionstun.URI, 0, len(stunlist.Servers()))
	for _, raw := range stunlist.Servers() {
		uri, err := pionstun.ParseURI(raw)
		if err != nil {
			return nil, fmt.Errorf("STUN 配置无效 %q: %w", raw, err)
		}
		uris = append(uris, uri)
	}

	tcpListener, err := net.Listen("tcp4", "0.0.0.0:0")
	if err != nil {
		return nil, fmt.Errorf("TCP 打洞监听失败: %w", err)
	}
	loggerFactory := logging.NewDefaultLoggerFactory()
	tcpMux := pionice.NewTCPMuxDefault(pionice.TCPMuxParams{
		Listener: tcpListener,
		Logger:   loggerFactory.NewLogger("noa-tcp-mux"),
	})

	agent, err := pionice.NewAgentWithOptions(
		pionice.WithUrls(uris),
		pionice.WithNetworkTypes([]pionice.NetworkType{pionice.NetworkTypeUDP4, pionice.NetworkTypeUDP6, pionice.NetworkTypeTCP4}),
		pionice.WithTCPMux(tcpMux),
	)
	if err != nil {
		_ = tcpMux.Close()
		return nil, err
	}

	session := &Session{
		deviceID:    deviceID,
		peerID:      peerID,
		controlling: controlling,
		signal:      signal,
		agent:       agent,
		tcpMux:      tcpMux,
		remoteDone:  make(chan struct{}),
	}
	if err := agent.OnCandidate(session.onCandidate); err != nil {
		_ = agent.Close()
		_ = tcpMux.Close()
		return nil, err
	}
	return session, nil
}

// SetOnConnected 设置连接建立后的回调（响应方用于启动文件服务）
func (s *Session) SetOnConnected(fn func(*Connection)) {
	s.onConnected = fn
}

func (s *Session) onCandidate(candidate pionice.Candidate) {
	if candidate == nil {
		_ = s.signal(protocol.SignalMessage{Type: protocol.TypeSignalCandidate, From: s.deviceID, To: s.peerID, Candidate: ""})
		return
	}
	_ = s.signal(protocol.SignalMessage{Type: protocol.TypeSignalCandidate, From: s.deviceID, To: s.peerID, Candidate: candidate.Marshal()})
}

// Start 收集候选并发送 offer/answer（含 ufrag/pwd）。
func (s *Session) Start() error {
	ufrag, pwd, err := s.agent.GetLocalUserCredentials()
	if err != nil {
		return err
	}
	msgType := protocol.TypeSignalAnswer
	if s.controlling {
		msgType = protocol.TypeSignalOffer
	}
	if err := s.signal(protocol.SignalMessage{
		Type: msgType, From: s.deviceID, To: s.peerID, Ufrag: ufrag, Pwd: pwd,
	}); err != nil {
		return err
	}
	return s.agent.GatherCandidates()
}

// HandleSignal 处理远端 offer/answer/candidate；首次收到 credentials 后启动连接。
func (s *Session) HandleSignal(msg protocol.SignalMessage) error {
	if msg.Ufrag != "" && msg.Pwd != "" {
		s.remoteUfrag = msg.Ufrag
		s.remotePwd = msg.Pwd
		if err := s.agent.SetRemoteCredentials(msg.Ufrag, msg.Pwd); err != nil {
			return err
		}
	}
	if msg.Candidate != "" {
		candidate, err := pionice.UnmarshalCandidate(msg.Candidate)
		if err != nil {
			return fmt.Errorf("解析 ICE candidate 失败: %w", err)
		}
		if err := s.agent.AddRemoteCandidate(candidate); err != nil {
			return err
		}
	}
	select {
	case <-s.remoteDone:
		return nil
	default:
	}
	if s.remoteUfrag == "" || s.remotePwd == "" {
		return nil
	}
	close(s.remoteDone)
	go s.connect()
	return nil
}

func (s *Session) connect() {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var conn *pionice.Conn
	var err error
	if s.controlling {
		conn, err = s.agent.Dial(ctx, s.remoteUfrag, s.remotePwd)
	} else {
		conn, err = s.agent.Accept(ctx, s.remoteUfrag, s.remotePwd)
	}
	s.mu.Lock()
	s.conn = conn
	if conn != nil {
		s.reader = bufio.NewReader(conn)
	}
	callback := s.onConnected
	s.mu.Unlock()
	if err != nil {
		_ = s.signal(protocol.SignalMessage{Type: protocol.TypeError, From: s.deviceID, To: s.peerID, Message: err.Error()})
		return
	}
	if conn != nil && callback != nil {
		s.connectedOnce.Do(func() {
			connection := NewConnection(conn, conn, conn.Close)
			connection.deadlineFn = conn.SetDeadline
			go callback(connection)
		})
	}

}

// ConnectionType 根据 ICE 选中的候选对归纳连接方式
func (s *Session) ConnectionType() string {
	pair, err := s.agent.GetSelectedCandidatePair()
	if err != nil || pair == nil {
		return ""
	}
	localType := pair.Local.Type()
	remoteType := pair.Remote.Type()
	if localType == pionice.CandidateTypeRelay || remoteType == pionice.CandidateTypeRelay {
		return "中继"
	}
	network := strings.ToLower(pair.Local.NetworkType().String())
	if strings.HasPrefix(network, "tcp") {
		return "直连tcp"
	}
	if localType == pionice.CandidateTypeHost && remoteType == pionice.CandidateTypeHost {
		return "直连udp"
	}
	return "打洞udp"
}

// Conn 返回已建立的直连（阻塞等待，超时返回错误）。
func (s *Session) Conn(timeout time.Duration) (*Connection, error) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		conn := s.conn
		s.mu.Unlock()
		if conn != nil {
			connection := NewConnection(conn, conn, conn.Close)
			connection.deadlineFn = conn.SetDeadline
			return connection, nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return nil, fmt.Errorf("ICE 直连超时")
}

// Close 关闭会话
func (s *Session) Close() error {
	var err error
	s.closeOnce.Do(func() {
		if s.agent != nil {
			err = s.agent.Close()
		}
		if s.tcpMux != nil {
			if muxErr := s.tcpMux.Close(); muxErr != nil && err == nil {
				err = muxErr
			}
		}
	})
	return err
}
