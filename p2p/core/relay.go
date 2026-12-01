package core

import (
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"noaHandler/p2p/file"
	"noaHandler/p2p/identity"
	"noaHandler/p2p/protocol"
	"noaHandler/p2p/relay"
	"noaHandler/p2p/session"
)

const (
	relayHandshakeTimeout  = 12 * time.Second
	connectionTypeWSSRelay = "wss_relay"
)

type relaySession struct {
	id        string
	peerID    string
	initiator bool
	local     *relay.KeyPair
	secret    atomic.Pointer[relay.Session]
	conn      *relayConn
	ready     chan struct{}
	readyOnce sync.Once
	mu        sync.Mutex
	finished  bool
	err       error
	closeOnce sync.Once
}

func (s *relaySession) finish(err error) {
	s.mu.Lock()
	if !s.finished {
		s.finished = true
		s.err = err
	}
	s.mu.Unlock()
	s.readyOnce.Do(func() { close(s.ready) })
}

func (s *relaySession) result() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.err
}

type relayAddr struct {
	network string
	address string
}

func (a relayAddr) Network() string { return a.network }
func (a relayAddr) String() string  { return a.address }

type relayConn struct {
	sessionID string
	idMu      sync.RWMutex
	peerID    string
	secret    atomic.Pointer[relay.Session]
	send      func([]byte) error
	in        chan []byte
	closed    chan struct{}
	closeOnce sync.Once
	mu        sync.Mutex
	deadline  time.Time
	readBuf   []byte
	writeMu   sync.Mutex
}

func newRelayConn(sessionID, peerID string, send func([]byte) error) *relayConn {
	return &relayConn{
		sessionID: sessionID,
		peerID:    peerID,
		send:      send,
		in:        make(chan []byte, 128),
		closed:    make(chan struct{}),
	}
}

func (c *relayConn) id() string {
	c.idMu.RLock()
	defer c.idMu.RUnlock()
	return c.sessionID
}

func (c *relayConn) setSessionID(id string) {
	c.idMu.Lock()
	c.sessionID = id
	c.idMu.Unlock()
}

func (c *relayConn) deliver(data []byte) {
	select {
	case <-c.closed:
		return
	default:
	}
	select {
	case c.in <- data:
	default:
		go func() {
			select {
			case c.in <- data:
			case <-c.closed:
			}
		}()
	}
}

func (c *relayConn) Read(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	for len(c.readBuf) == 0 {
		select {
		case data := <-c.in:
			c.readBuf = data
			continue
		default:
		}
		c.mu.Lock()
		deadline := c.deadline
		c.mu.Unlock()
		var timer *time.Timer
		var timeout <-chan time.Time
		if !deadline.IsZero() {
			remaining := time.Until(deadline)
			if remaining <= 0 {
				return 0, os.ErrDeadlineExceeded
			}
			timer = time.NewTimer(remaining)
			timeout = timer.C
		}
		select {
		case data := <-c.in:
			if timer != nil {
				timer.Stop()
			}
			c.readBuf = data
		case <-timeout:
			return 0, os.ErrDeadlineExceeded
		case <-c.closed:
			if timer != nil {
				timer.Stop()
			}
			return 0, io.EOF
		}
	}
	n := copy(b, c.readBuf)
	c.readBuf = c.readBuf[n:]
	return n, nil
}

func (c *relayConn) Write(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	select {
	case <-c.closed:
		return 0, io.ErrClosedPipe
	default:
	}
	crypt := c.secret.Load()
	if crypt == nil {
		return 0, fmt.Errorf("relay 会话未就绪")
	}
	limit := crypt.MaxPlaintext()
	total := 0
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	for total < len(b) {
		end := total + limit
		if end > len(b) {
			end = len(b)
		}
		payload, err := crypt.Seal(b[total:end])
		if err != nil {
			return total, err
		}
		frame, err := relay.EncodeFrame(relay.FrameTypeData, c.id(), payload)
		if err != nil {
			return total, err
		}
		if err := c.send(frame); err != nil {
			return total, err
		}
		total = end
	}
	return total, nil
}

func (c *relayConn) Close() error {
	var err error
	c.closeOnce.Do(func() {
		close(c.closed)
		id := c.id()
		if id == "" {
			return
		}
		frame, frameErr := relay.EncodeFrame(relay.FrameTypeClose, id, nil)
		if frameErr != nil {
			err = frameErr
			return
		}
		err = c.send(frame)
	})
	return err
}

func (c *relayConn) closeLocal() {
	c.closeOnce.Do(func() { close(c.closed) })
}

func (c *relayConn) LocalAddr() net.Addr  { return relayAddr{connectionTypeWSSRelay, c.id()} }
func (c *relayConn) RemoteAddr() net.Addr { return relayAddr{connectionTypeWSSRelay, c.peerID} }

func (c *relayConn) SetDeadline(t time.Time) error {
	c.mu.Lock()
	c.deadline = t
	c.mu.Unlock()
	return nil
}

func (c *relayConn) SetReadDeadline(t time.Time) error  { return c.SetDeadline(t) }
func (c *relayConn) SetWriteDeadline(t time.Time) error { return nil }

func (m *Manager) sendBinary(data []byte) error {
	m.mu.RLock()
	conn := m.conn
	m.mu.RUnlock()
	if conn == nil {
		return fmt.Errorf("WSS 未连接")
	}
	m.writeMu.Lock()
	defer m.writeMu.Unlock()
	return conn.WriteMessage(websocket.BinaryMessage, data)
}

func (m *Manager) closeRelaySession(sess *relaySession, notify bool) {
	if sess == nil {
		return
	}
	sess.closeOnce.Do(func() {
		if notify {
			_ = sess.conn.Close()
		} else {
			sess.conn.closeLocal()
		}
		m.mu.Lock()
		if m.relaySessions[sess.id] == sess {
			delete(m.relaySessions, sess.id)
		}
		if m.relayByPeer[sess.peerID] == sess {
			delete(m.relayByPeer, sess.peerID)
		}
		if m.relayPending == sess {
			m.relayPending = nil
		}
		m.mu.Unlock()
	})
}

func (m *Manager) closeAllRelaySessions() []*relaySession {
	m.mu.Lock()
	sessions := make([]*relaySession, 0, len(m.relaySessions))
	for _, sess := range m.relaySessions {
		sessions = append(sessions, sess)
	}
	for _, sess := range m.relayByPeer {
		if _, ok := m.relaySessions[sess.id]; !ok {
			sessions = append(sessions, sess)
		}
	}
	m.relaySessions = make(map[string]*relaySession)
	m.relayByPeer = make(map[string]*relaySession)
	m.relayPending = nil
	m.mu.Unlock()
	for _, sess := range sessions {
		sess.conn.closeLocal()
	}
	return sessions
}

func (m *Manager) handleRelayBinary(data []byte) error {
	frame, err := relay.DecodeFrame(data)
	if err != nil {
		return err
	}
	m.mu.RLock()
	sess := m.relaySessions[frame.SessionID]
	m.mu.RUnlock()
	if sess == nil {
		return nil
	}
	if frame.Type == relay.FrameTypeClose {
		m.closeRelaySession(sess, false)
		return nil
	}
	if frame.Type != relay.FrameTypeData {
		return fmt.Errorf("未知 relay 帧类型: %d", frame.Type)
	}
	crypt := sess.secret.Load()
	if crypt == nil {
		return nil
	}
	plaintext, err := crypt.Open(frame.Payload)
	if err != nil {
		return err
	}
	sess.conn.deliver(plaintext)
	return nil
}

func (m *Manager) handleRelayInvite(msg protocol.SignalMessage) error {
	if msg.SessionID == "" || msg.From == "" || msg.From == m.deviceID {
		return fmt.Errorf("relay_invite 参数无效")
	}
	m.mu.RLock()
	previous := m.relayByPeer[msg.From]
	self := m.deviceID
	m.mu.RUnlock()
	if previous != nil {
		m.closeRelaySession(previous, true)
	}
	kp, err := relay.GenerateKeyPair()
	if err != nil {
		return err
	}
	sess := &relaySession{
		id:        msg.SessionID,
		peerID:    msg.From,
		initiator: false,
		local:     kp,
		conn:      newRelayConn(msg.SessionID, msg.From, m.sendBinary),
		ready:     make(chan struct{}),
	}
	m.mu.Lock()
	m.relaySessions[msg.SessionID] = sess
	m.relayByPeer[msg.From] = sess
	m.mu.Unlock()
	m.relayEvent("invite received from=%s, sending join", msg.From)
	return m.send(protocol.SignalMessage{
		Type: protocol.TypeRelayJoin, From: self, To: msg.From, SessionID: msg.SessionID,
	})
}

func (m *Manager) handleRelayJoinAck(msg protocol.SignalMessage) error {
	if msg.SessionID == "" {
		return nil
	}
	m.mu.Lock()
	sess := m.relayPending
	if sess == nil || sess.id != "" {
		m.mu.Unlock()
		return nil
	}
	sess.id = msg.SessionID
	sess.conn.setSessionID(msg.SessionID)
	m.relaySessions[msg.SessionID] = sess
	m.relayPending = nil
	m.mu.Unlock()
	m.relayEvent("join ack received id=%s, sending hello", msg.SessionID)
	pub := sess.local.PublicBytes()
	sig, err := m.signRelay(sess, relay.RoleInitiator, pub)
	if err != nil {
		sess.finish(err)
		return err
	}
	encoded, err := relay.EncodePublicKey(pub)
	if err != nil {
		sess.finish(err)
		return err
	}
	return m.send(protocol.SignalMessage{
		Type: protocol.TypeRelayHello, From: m.deviceID, To: sess.peerID, SessionID: sess.id,
		Ephemeral: encoded, Signature: base64.StdEncoding.EncodeToString(sig),
	})
}

func (m *Manager) signRelay(sess *relaySession, role string, pub []byte) ([]byte, error) {
	m.mu.RLock()
	ident := m.identity
	m.mu.RUnlock()
	if ident == nil {
		return nil, fmt.Errorf("设备身份未初始化")
	}
	return ident.SignBytes(relay.SignPayload(sess.id, role, pub)), nil
}

func (m *Manager) peerPublicKey(peerID string) (ed25519.PublicKey, error) {
	m.mu.RLock()
	var raw string
	for _, peer := range m.peers {
		if peer.DeviceID == peerID {
			raw = peer.PublicKey
			break
		}
	}
	m.mu.RUnlock()
	if raw == "" {
		return nil, fmt.Errorf("peer 公钥不可用: %s", peerID)
	}
	pub, err := identity.ParsePublicKey(raw)
	if err != nil {
		return nil, err
	}
	if identity.DeviceIDFromPublicKey(pub) != peerID {
		return nil, fmt.Errorf("peer 公钥与设备 ID 不匹配: %s", peerID)
	}
	return pub, nil
}

func (m *Manager) handleRelayHello(msg protocol.SignalMessage, isAck bool) error {
	if msg.SessionID == "" || msg.From == "" || msg.Ephemeral == "" || msg.Signature == "" {
		return fmt.Errorf("relay hello 参数无效")
	}
	m.mu.RLock()
	sess := m.relaySessions[msg.SessionID]
	self := m.deviceID
	svc := m.fileSvc
	m.mu.RUnlock()
	if sess == nil {
		return nil
	}
	if msg.From != sess.peerID {
		return fmt.Errorf("relay hello 设备不匹配")
	}
	ephemeral, err := relay.DecodePublicKey(msg.Ephemeral)
	if err != nil {
		return err
	}
	sig, err := base64.StdEncoding.DecodeString(msg.Signature)
	if err != nil {
		return err
	}
	role := relay.RoleInitiator
	if isAck {
		role = relay.RoleResponder
	}
	m.relayEvent("hello received from=%s isAck=%v", msg.From, isAck)
	peerPub, err := m.peerPublicKey(sess.peerID)
	if err != nil {
		m.relayEvent("hello peer pubkey failed: %v", err)
		return err
	}
	if err := identity.VerifyBytes(peerPub, relay.SignPayload(sess.id, role, ephemeral), sig); err != nil {
		m.relayEvent("hello verify failed: %v", err)
		return fmt.Errorf("relay 签名验证失败: %w", err)
	}
	var crypt *relay.Session
	if isAck {
		crypt, err = relay.NewInitiator(sess.id, sess.local, ephemeral)
	} else {
		crypt, err = relay.NewResponder(sess.id, sess.local, ephemeral)
	}
	if err != nil {
		sess.finish(err)
		return err
	}
	sess.secret.Store(crypt)
	sess.conn.secret.Store(crypt)
	m.markRelayConnected(sess)
	if isAck {
		sess.finish(nil)
		return nil
	}
	pub := sess.local.PublicBytes()
	signed, err := m.signRelay(sess, relay.RoleResponder, pub)
	if err != nil {
		sess.finish(err)
		return err
	}
	encoded, err := relay.EncodePublicKey(pub)
	if err != nil {
		sess.finish(err)
		return err
	}
	if err := m.send(protocol.SignalMessage{
		Type: protocol.TypeRelayHelloAck, From: self, To: sess.peerID, SessionID: sess.id,
		Ephemeral: encoded, Signature: base64.StdEncoding.EncodeToString(signed),
	}); err != nil {
		sess.finish(err)
		return err
	}
	if svc != nil {
		go func() {
			_ = svc.Serve(session.NewConnection(sess.conn, sess.conn, sess.conn.Close), func(string) {
				m.markRelayConnected(sess)
			})
		}()
	}
	sess.finish(nil)
	return nil
}

func (m *Manager) markRelayConnected(sess *relaySession) {
	m.relayEvent("connected peer=%s", sess.peerID)
	m.mu.Lock()
	if m.status.PeerTypes == nil {
		m.status.PeerTypes = make(map[string]string)
	}
	m.status.PeerTypes[sess.peerID] = connectionTypeWSSRelay
	current := kindFromString(m.status.ConnectionType)
	if current == connKindNone || priority(connKindRelay) <= priority(current) {
		m.connectionType = connectionTypeWSSRelay
		m.status.ConnectionType = connectionTypeWSSRelay
	}
	m.mu.Unlock()
	m.sendInventory()
}

func (m *Manager) RequestRelay(peerID string) (net.Conn, error) {
	sess, err := m.requestRelaySession(peerID)
	if err != nil {
		return nil, err
	}
	return sess.conn, nil
}

func (m *Manager) requestRelayConn(peerID string) (*session.Connection, error) {
	sess, err := m.requestRelaySession(peerID)
	if err != nil {
		return nil, err
	}
	return session.NewConnection(sess.conn, sess.conn, sess.conn.Close), nil
}

func (m *Manager) requestRelaySession(peerID string) (*relaySession, error) {
	peerID = strings.TrimSpace(peerID)
	m.mu.RLock()
	self := m.deviceID
	connected := m.status.Connected
	existing := m.relayByPeer[peerID]
	stopCh := m.stopCh
	m.mu.RUnlock()
	if peerID == "" || peerID == self {
		return nil, fmt.Errorf("relay 目标设备无效")
	}
	if !connected {
		return nil, fmt.Errorf("WSS 未连接")
	}
	if existing != nil && existing.initiator {
		select {
		case <-existing.ready:
			if err := existing.result(); err == nil {
				return existing, nil
			}
			m.closeRelaySession(existing, true)
		default:
		}
	}
	m.relayDialMu.Lock()
	defer m.relayDialMu.Unlock()
	m.mu.RLock()
	existing = m.relayByPeer[peerID]
	m.mu.RUnlock()
	if existing != nil && existing.initiator {
		select {
		case <-existing.ready:
			if err := existing.result(); err == nil {
				return existing, nil
			}
			m.closeRelaySession(existing, true)
		default:
		}
	}
	kp, err := relay.GenerateKeyPair()
	if err != nil {
		return nil, err
	}
	sess := &relaySession{
		peerID:    peerID,
		initiator: true,
		local:     kp,
		conn:      newRelayConn("", peerID, m.sendBinary),
		ready:     make(chan struct{}),
	}
	m.mu.Lock()
	m.relayPending = sess
	m.relayByPeer[peerID] = sess
	m.mu.Unlock()
	if err := m.send(protocol.SignalMessage{Type: protocol.TypeRelayRequest, From: self, To: peerID}); err != nil {
		m.relayEvent("request send failed: %v", err)
		m.mu.Lock()
		if m.relayPending == sess {
			m.relayPending = nil
		}
		if m.relayByPeer[peerID] == sess {
			delete(m.relayByPeer, peerID)
		}
		m.mu.Unlock()
		return nil, err
	}
	timer := time.NewTimer(relayHandshakeTimeout)
	defer timer.Stop()
	select {
	case <-sess.ready:
		m.relayEvent("request ready peer=%s", peerID)
		if err := sess.result(); err != nil {
			m.relayEvent("request result failed: %v", err)
			m.closeRelaySession(sess, true)
			return nil, err
		}
		return sess, nil
	case <-stopCh:
		m.closeRelaySession(sess, false)
		return nil, fmt.Errorf("组网连接已停止")
	case <-timer.C:
		err := fmt.Errorf("relay 握手超时: %s", peerID)
		m.relayEvent("handshake timeout peer=%s", peerID)
		m.markError(err)
		m.closeRelaySession(sess, true)
		return nil, err
	}
}

func (m *Manager) RequestFileViaRelay(fileMD5, destDir string) (string, error) {
	fileMD5 = strings.ToLower(strings.TrimSpace(fileMD5))
	if !isMD5(fileMD5) {
		return "", fmt.Errorf("文件 MD5 格式无效")
	}
	m.mu.RLock()
	peers := append([]protocol.PeerInfo(nil), m.peers...)
	svc := m.fileSvc
	m.mu.RUnlock()
	if svc == nil {
		return "", fmt.Errorf("文件服务未初始化")
	}
	var lastErr error
	matched := false
	for _, peer := range peers {
		if !contains(peer.MD5s, fileMD5) {
			continue
		}
		matched = true
		conn, err := m.requestRelayConn(peer.DeviceID)
		if err != nil {
			lastErr = err
			continue
		}
		path, err := svc.Request(conn, fileMD5, destDir, file.StreamChunkSize)
		if err == nil {
			return path, nil
		}
		lastErr = err
	}
	if !matched {
		return "", fmt.Errorf("没有peer提供该MD5（peer数%d）", len(peers))
	}
	return "", lastErr
}
