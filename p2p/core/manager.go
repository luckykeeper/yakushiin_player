package core

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand"
	"net"
	"net/url"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"noaHandler/p2p/discovery"
	"noaHandler/p2p/file"
	"noaHandler/p2p/holepunch"
	"noaHandler/p2p/identity"
	"noaHandler/p2p/nat"
	"noaHandler/p2p/protocol"
	"noaHandler/p2p/quic"
	"noaHandler/p2p/transport"
)

type LinkStatus struct {
	PeerID     string `json:"peerId"`
	Kind       string `json:"kind"`
	Role       string `json:"role"`
	BytesSent  int64  `json:"bytesSent"`
	BytesRecv  int64  `json:"bytesRecv"`
	LastActive string `json:"lastActive"`
}

type Status struct {
	Enabled         bool                  `json:"enabled"`
	Connected       bool                  `json:"connected"`
	DeviceID        string                `json:"deviceId"`
	Peers           []string              `json:"peers"`
	PeerTypes       map[string]string     `json:"peerTypes"`
	PeerNames       map[string]string     `json:"peerNames"`
	Links           map[string]LinkStatus `json:"links"`
	ConnectionType  string                `json:"connectionType"`
	LastRequestKind string                `json:"lastRequestKind"`
	LastHolePunch   holepunch.Event       `json:"lastHolePunch"`
	HolePunchEvents []holepunch.Event     `json:"holePunchEvents"`
	LastRelayEvent  string                `json:"lastRelayEvent"`
	RequestProgress file.RequestProgress  `json:"requestProgress"`
	LastError       string                `json:"lastError"`
}

type Manager struct {
	mu         sync.RWMutex
	token      string
	apiURL     string
	deviceID   string
	deviceName string
	musicDir   string
	wsURL      string
	identity   *identity.Identity

	conn        *websocket.Conn
	writeMu     sync.Mutex
	stopCh      chan struct{}
	ctx         context.Context
	cancel      context.CancelFunc
	gen         uint64
	pingRunning bool

	peers           []protocol.PeerInfo
	peerTypes       map[string]string
	allowed         map[string]string
	fileSvc         *file.Service
	status          Status
	connectionType  string
	lastRequestKind string
	lastHolePunch   holepunch.Event
	holePunchEvents []holepunch.Event
	lastRelayEvent  string

	port        int
	localIPs    []net.IP
	localAddrs  []string
	publicAddrs []string
	natType     string
	natInfo     nat.Info

	tcpLn     net.Listener
	quicLn    *quic.Listener
	discovery *discovery.Manager

	links           map[string]*peerLink
	relayLinks      map[string]*peerLink
	inbound         []*peerLink
	states          map[string]*peerState
	discovered      map[string][]string
	discoveredNames map[string]string
	dialer          peerConnector

	relayDialMu       sync.Mutex
	relaySessions     map[string]*relaySession
	relayByPeer       map[string]*relaySession
	relayPending      *relaySession
	holePunchWaiters  map[string]chan map[string]any
	holePunchRequests map[string]map[string]any
}

func NewManager() *Manager {
	m := &Manager{
		allowed:           make(map[string]string),
		peerTypes:         make(map[string]string),
		links:             make(map[string]*peerLink),
		relayLinks:        make(map[string]*peerLink),
		states:            make(map[string]*peerState),
		discovered:        make(map[string][]string),
		discoveredNames:   make(map[string]string),
		relaySessions:     make(map[string]*relaySession),
		relayByPeer:       make(map[string]*relaySession),
		holePunchWaiters:  make(map[string]chan map[string]any),
		holePunchRequests: make(map[string]map[string]any),
		holePunchEvents:   make([]holepunch.Event, 0),
		status:            Status{Peers: []string{}, PeerTypes: map[string]string{}, PeerNames: map[string]string{}},
	}
	m.dialer = &managerConnector{m: m}
	return m
}

func isMD5(value string) bool {
	if len(value) != 32 {
		return false
	}
	for _, r := range value {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') && (r < 'A' || r > 'F') {
			return false
		}
	}
	return true
}

func relayWSURL(apiURL string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(apiURL))
	if err != nil || parsed.Host == "" {
		return "", fmt.Errorf("网关地址无效: %q", apiURL)
	}
	scheme := strings.ToLower(parsed.Scheme)
	switch scheme {
	case "http":
		scheme = "ws"
	case "https":
		scheme = "wss"
	case "ws", "wss":
	default:
		return "", fmt.Errorf("网关协议无效: %q", parsed.Scheme)
	}
	path := parsed.Path
	if index := strings.Index(path, "/noaHandler"); index >= 0 {
		path = path[:index]
	} else if index := strings.Index(path, "/noaPlayer"); index >= 0 {
		path = path[:index]
	} else {
		path = ""
	}
	path = strings.TrimRight(path, "/") + "/noaHandler/noaPlayer/relay/ws"
	return scheme + "://" + parsed.Host + path, nil
}

func (m *Manager) Start(token, apiURL, deviceID, deviceName, musicDir string) error {
	if token == "" || apiURL == "" || musicDir == "" {
		return fmt.Errorf("token/apiURL/musicDir 不能为空")
	}
	wsURL, err := relayWSURL(apiURL)
	if err != nil {
		return err
	}
	ident, err := identity.LoadOrCreate(filepath.Dir(musicDir))
	if err != nil {
		return fmt.Errorf("加载设备身份失败: %w", err)
	}
	deviceID = ident.DeviceID()
	if deviceName == "" {
		deviceName = deviceID
	}

	m.mu.RLock()
	running := m.stopCh != nil || m.conn != nil || m.ctx != nil || m.status.Enabled
	m.mu.RUnlock()
	if running {
		_ = m.Stop()
	}

	m.mu.Lock()
	m.gen++
	gen := m.gen
	stopCh := make(chan struct{})
	ctx, cancel := context.WithCancel(context.Background())
	m.stopCh = stopCh
	m.ctx = ctx
	m.cancel = cancel
	m.token = token
	m.apiURL = apiURL
	m.deviceID = deviceID
	m.deviceName = deviceName
	m.musicDir = musicDir
	m.wsURL = wsURL
	m.identity = ident
	m.fileSvc = file.NewService(token, deviceID)
	m.allowed = make(map[string]string)
	m.peers = nil
	m.peerTypes = make(map[string]string)
	m.links = make(map[string]*peerLink)
	m.relayLinks = make(map[string]*peerLink)
	m.inbound = nil
	m.states = make(map[string]*peerState)
	m.discovered = make(map[string][]string)
	m.discoveredNames = make(map[string]string)
	m.dialer = &managerConnector{m: m}
	m.port = transport.FindPort()
	m.localIPs = transport.LocalIPs()
	m.localAddrs = addressesForIPs(m.localIPs, m.port)
	m.publicAddrs = nil
	m.natType = ""
	m.natInfo = nat.Info{}
	m.holePunchWaiters = make(map[string]chan map[string]any)
	m.holePunchRequests = make(map[string]map[string]any)
	m.status = Status{Enabled: true, Connected: false, DeviceID: deviceID, Peers: []string{}, PeerTypes: map[string]string{}, PeerNames: map[string]string{}}
	m.connectionType = ""
	m.lastRequestKind = ""
	m.lastHolePunch = holepunch.Event{}
	m.holePunchEvents = make([]holepunch.Event, 0)
	m.pingRunning = false
	m.mu.Unlock()

	m.startListeners(ctx, gen)
	m.startDiscovery(ctx, gen)
	go m.detectNAT(ctx, gen)

	if err := m.startOnce(gen, stopCh); err != nil {
		m.markError(err)
		go m.retryLoop(gen, stopCh)
		return err
	}
	return nil
}

func (m *Manager) startOnce(gen uint64, stopCh chan struct{}) error {
	m.mu.RLock()
	wsURL := m.wsURL
	m.mu.RUnlock()
	if wsURL == "" {
		return fmt.Errorf("网关地址未配置")
	}
	dialConn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		return fmt.Errorf("连接 WSS 中继失败: %w", err)
	}
	m.mu.Lock()
	if m.gen != gen {
		m.mu.Unlock()
		_ = dialConn.Close()
		return fmt.Errorf("组网连接已停止")
	}
	oldConn := m.conn
	m.conn = dialConn
	m.status.Connected = false
	m.status.LastError = ""
	m.mu.Unlock()
	if oldConn != nil && oldConn != dialConn {
		_ = oldConn.Close()
	}
	go m.readLoop(dialConn, stopCh, gen)
	m.mu.Lock()
	startPing := !m.pingRunning
	if startPing {
		m.pingRunning = true
	}
	m.mu.Unlock()
	if startPing {
		go m.pingLoop(stopCh, gen)
	}
	return nil
}

func (m *Manager) retryLoop(gen uint64, stopCh chan struct{}) {
	delay := 5 * time.Second
	for {
		select {
		case <-stopCh:
			return
		case <-time.After(delay):
		}
		m.mu.RLock()
		active := m.gen == gen && m.status.Enabled && !m.status.Connected
		m.mu.RUnlock()
		if !active {
			return
		}
		if err := m.startOnce(gen, stopCh); err != nil {
			m.markError(err)
			delay *= 2
			if delay > 60*time.Second {
				delay = 60 * time.Second
			}
			continue
		}
		return
	}
}

func (m *Manager) SetAllowedMD5s(md5s []string) {
	m.mu.Lock()
	m.allowed = make(map[string]string, len(md5s))
	for _, item := range md5s {
		item = strings.ToLower(strings.TrimSpace(item))
		if isMD5(item) {
			m.allowed[item] = strings.TrimRight(m.musicDir, "/") + "/" + item
		}
	}
	svc := m.fileSvc
	allowed := m.allowed
	m.mu.Unlock()
	if svc != nil {
		svc.SetFiles(allowed)
	}
	m.sendInventory()
}

func (m *Manager) StatusJSON() string {
	m.mu.RLock()
	status := m.status
	status.Peers = append([]string{}, m.status.Peers...)
	status.PeerTypes = make(map[string]string, len(m.peerTypes))
	for id, connType := range m.peerTypes {
		status.PeerTypes[id] = connType
	}
	names := make(map[string]string, len(m.status.PeerNames))
	for id, name := range m.status.PeerNames {
		names[id] = name
	}
	status.PeerNames = names
	links := make(map[string]LinkStatus)
	addLink := func(link *peerLink) {
		if link == nil || link.peerID == "" {
			return
		}
		if _, exists := links[link.peerID]; exists {
			return
		}
		stats := link.snapshot()
		role := "initiator"
		if link.role == linkResponder {
			role = "responder"
		}
		lastActive := ""
		if !stats.LastActive.IsZero() {
			lastActive = stats.LastActive.Format(time.RFC3339)
		}
		links[link.peerID] = LinkStatus{
			PeerID: link.peerID, Kind: kindString(link.kind), Role: role,
			BytesSent: stats.BytesSent, BytesRecv: stats.BytesRecv, LastActive: lastActive,
		}
	}
	for _, link := range m.links {
		addLink(link)
	}
	for _, link := range m.relayLinks {
		addLink(link)
	}
	for _, link := range m.inbound {
		addLink(link)
	}
	status.Links = links
	// 基于实时链路计算，避免 m.connectionType 的陈旧赋值导致状态误报
	status.ConnectionType = m.connectionTypeFromLinksLocked()
	status.LastRequestKind = m.lastRequestKind
	status.LastHolePunch = m.lastHolePunch
	status.HolePunchEvents = append([]holepunch.Event(nil), m.holePunchEvents...)
	status.LastRelayEvent = m.lastRelayEvent
	svc := m.fileSvc
	m.mu.RUnlock()
	if svc != nil {
		status.RequestProgress = svc.Progress()
	}
	payload, err := json.Marshal(status)
	if err != nil {
		return `{"enabled":false,"peers":[]}`
	}
	return string(payload)
}

func (m *Manager) Stop() error {
	m.mu.Lock()
	m.gen++
	if m.stopCh != nil {
		close(m.stopCh)
		m.stopCh = nil
	}
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
		m.ctx = nil
	}
	conn := m.conn
	tcpLn := m.tcpLn
	quicLn := m.quicLn
	disc := m.discovery
	links := make([]*peerLink, 0, len(m.links)+len(m.relayLinks)+len(m.inbound))
	for _, link := range m.links {
		links = append(links, link)
	}
	for _, link := range m.relayLinks {
		links = append(links, link)
	}
	links = append(links, m.inbound...)
	states := make([]*peerState, 0, len(m.states))
	for _, state := range m.states {
		states = append(states, state)
	}
	m.conn = nil
	m.tcpLn = nil
	m.quicLn = nil
	m.discovery = nil
	m.links = make(map[string]*peerLink)
	m.relayLinks = make(map[string]*peerLink)
	m.inbound = nil
	m.states = make(map[string]*peerState)
	m.discovered = make(map[string][]string)
	m.localAddrs = nil
	m.publicAddrs = nil
	m.status.Enabled = false
	m.status.Connected = false
	m.status.Peers = []string{}
	m.status.PeerTypes = map[string]string{}
	m.status.PeerNames = map[string]string{}
	m.discoveredNames = make(map[string]string)
	m.connectionType = ""
	m.lastRequestKind = ""
	m.lastHolePunch = holepunch.Event{}
	m.holePunchEvents = make([]holepunch.Event, 0)
	m.pingRunning = false
	m.mu.Unlock()

	if conn != nil {
		_ = conn.Close()
	}
	if tcpLn != nil {
		_ = tcpLn.Close()
	}
	if quicLn != nil {
		_ = quicLn.Close()
	}
	if disc != nil {
		disc.Stop()
	}
	for _, state := range states {
		state.mu.Lock()
		cancel := state.cancel
		state.cancel = nil
		state.mu.Unlock()
		if cancel != nil {
			cancel()
		}
	}
	for _, link := range links {
		_ = link.Close()
	}
	m.closeAllRelaySessions()
	return nil
}

func (m *Manager) send(msg protocol.SignalMessage) error {
	m.mu.RLock()
	conn := m.conn
	m.mu.RUnlock()
	if conn == nil {
		return fmt.Errorf("WSS 未连接")
	}
	m.writeMu.Lock()
	defer m.writeMu.Unlock()
	return conn.WriteJSON(msg)
}

func (m *Manager) markError(err error) {
	m.mu.Lock()
	m.status.LastError = err.Error()
	m.mu.Unlock()
}

func (m *Manager) readLoop(conn *websocket.Conn, stopCh chan struct{}, gen uint64) {
	for {
		messageType, data, err := conn.ReadMessage()
		if err != nil {
			m.mu.Lock()
			retry := m.gen == gen && m.status.Enabled
			if retry {
				m.status.LastError = err.Error()
				m.status.Connected = false
			}
			m.mu.Unlock()
			if retry {
				go m.retryLoop(gen, stopCh)
			}
			return
		}
		select {
		case <-stopCh:
			return
		default:
		}
		m.mu.Lock()
		stale := m.gen != gen
		if !stale {
			m.status.LastError = ""
		}
		m.mu.Unlock()
		if stale {
			return
		}
		if messageType == websocket.BinaryMessage {
			if err := m.handleRelayBinary(data); err != nil {
				m.markError(err)
			}
			continue
		}
		if messageType != websocket.TextMessage {
			continue
		}
		var msg protocol.SignalMessage
		if err := json.Unmarshal(data, &msg); err != nil {
			m.markError(fmt.Errorf("信令格式无效: %w", err))
			continue
		}
		if err := m.handleMessage(msg); err != nil {
			m.markError(err)
		}
	}
}

func (m *Manager) pingLoop(stopCh chan struct{}, gen uint64) {
	ticker := time.NewTicker(20 * time.Second)
	defer ticker.Stop()
	ticks := 0
	for {
		select {
		case <-stopCh:
			return
		case <-ticker.C:
			m.mu.RLock()
			stale := m.gen != gen
			m.mu.RUnlock()
			if stale {
				return
			}
			ips := transport.LocalIPs()
			m.mu.RLock()
			oldIPs := append([]net.IP(nil), m.localIPs...)
			m.mu.RUnlock()
			ipChanged := ipSetChanged(oldIPs, ips)
			m.mu.Lock()
			m.localIPs = ips
			m.localAddrs = addressesForIPs(ips, m.port)
			m.mu.Unlock()
			// 本地 IP 集合变化（含接口增删，如 WiFi 关闭后只剩蜂窝、但蜂窝 IP 未变）
			// 说明网络路径可能改变，重新检测 NAT 并对所有 peer 重判打洞可行性。
			ticks++
			// 每 15 次（约 5 分钟）强制重测一次，兜底"IP 未变但 NAT 映射老化/重建"的场景。
			if ipChanged || ticks%15 == 0 {
				m.relayEvent("re-detect NAT: ipChanged=%v periodic=%v", ipChanged, ticks%15 == 0)
				if ipChanged {
					// 网络出口变化后旧链路必然失效，先清理，避免 stale link 阻碍重新拨号。
					m.mu.RLock()
					peers := make([]string, 0, len(m.peers))
					for _, peer := range m.peers {
						if peer.DeviceID != "" && peer.DeviceID != m.deviceID {
							peers = append(peers, peer.DeviceID)
						}
					}
					m.mu.RUnlock()
					for _, peerID := range peers {
						m.dropPeerLinks(peerID)
						// 通知对端：我的网络变了，请丢弃指向我的 stale link 并重判。
						if err := m.send(protocol.SignalMessage{Type: protocol.TypeNetworkChanged, From: m.deviceID, To: peerID}); err != nil {
							m.markError(err)
						}
					}
				}
				go m.detectNAT(m.ctx, gen)
			}
			if err := m.sendPeerAddr(); err != nil {
				m.markError(err)
			}
			if err := m.send(protocol.SignalMessage{Type: protocol.TypePing}); err != nil {
				m.markError(err)
			}
			if err := m.send(protocol.SignalMessage{Type: protocol.TypePeersQuery}); err != nil {
				m.markError(err)
			}
			// 网络切换后打洞可能失败，定期给尚未建立直连的对端重试机会；
			// 已有更优直连链路时 dialBuckets 会直接跳过，失败频率仍受退避限制。
			// 注意必须遍历 peers 的 DeviceID，不能遍历 m.allowed（其 key 是文件 MD5）。
			m.mu.RLock()
			peerIDs := make([]string, 0, len(m.peers))
			for _, peer := range m.peers {
				if peer.DeviceID != "" && peer.DeviceID != m.deviceID {
					peerIDs = append(peerIDs, peer.DeviceID)
				}
			}
			m.mu.RUnlock()
			for _, peerID := range peerIDs {
				kind := m.linkKind(peerID)
				if kind == connKindNone || priority(kind) > priority(connKindUDPPunch) {
					m.reconcilePeer(peerID)
				}
			}
		}
	}
}

func (m *Manager) relayEvent(format string, args ...any) {
	m.mu.Lock()
	m.lastRelayEvent = fmt.Sprintf(format, args...)
	m.mu.Unlock()
}

func (m *Manager) exchangeHolePunch(ctx context.Context, peerID string, data map[string]any) (map[string]any, error) {
	tid := strconv.FormatUint(rand.Uint64(), 10)
	ch := make(chan map[string]any, 1)
	m.mu.Lock()
	m.holePunchWaiters[tid] = ch
	m.holePunchRequests[tid] = data
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.holePunchWaiters, tid)
		delete(m.holePunchRequests, tid)
		m.mu.Unlock()
	}()
	msg := protocol.SignalMessage{Type: protocol.TypeHolePunch, To: peerID, SessionID: tid, Data: data}
	if err := m.send(msg); err != nil {
		return nil, err
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case result := <-ch:
		if result == nil {
			return nil, fmt.Errorf("hole punch 响应为空")
		}
		return result, nil
	}
}

func (m *Manager) holePunchHelloRequest() map[string]any {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, data := range m.holePunchRequests {
		if data[holepunch.KeyAction] == holepunch.ActionHello {
			return data
		}
	}
	return nil
}

func (m *Manager) handleHolePunchSignal(msg protocol.SignalMessage, isAck bool) error {
	if msg.SessionID == "" || msg.From == "" {
		return nil
	}
	m.mu.RLock()
	ch := m.holePunchWaiters[msg.SessionID]
	m.mu.RUnlock()
	if ch != nil {
		select {
		case ch <- msg.Data:
		default:
		}
	}
	if isAck {
		return nil
	}
	response := m.holePunchHelloRequest()
	if response == nil {
		// 本地没有正在进行的打洞请求时，不能把对方数据原样回显，
		// 否则对方会把自己的地址当作打洞目标。回带本地 endpoint 的 hello 响应。
		if req := msg.Data; req != nil {
			m.mu.RLock()
			info, port := m.natInfo, m.port
			m.mu.RUnlock()
			response = holepunch.HelloResponse(req, info, port)
		}
	}
	if response == nil {
		return nil
	}
	return m.send(protocol.SignalMessage{
		Type: protocol.TypeHolePunchAck, From: m.deviceID, To: msg.From,
		SessionID: msg.SessionID, Data: response,
	})
}

func (m *Manager) handleMessage(msg protocol.SignalMessage) error {
	switch msg.Type {
	case protocol.TypePing, protocol.TypePong, protocol.TypeInventoryAck, protocol.TypePeerAddrAck:
		return nil
	case protocol.TypeChallenge:
		m.mu.RLock()
		ident := m.identity
		token := m.token
		deviceID := m.deviceID
		name := m.deviceName
		m.mu.RUnlock()
		if ident == nil || msg.Nonce == "" {
			return fmt.Errorf("challenge 无效")
		}
		return m.send(protocol.SignalMessage{
			Type: protocol.TypeAuth, Token: token, DeviceID: deviceID, Name: name,
			Nonce: msg.Nonce, PublicKey: ident.PublicKeyBase64(), Signature: ident.Sign(msg.Nonce, name),
		})
	case protocol.TypeAuthOK:
		return m.onAuthOK()
	case protocol.TypePeers:
		return m.handlePeers(msg.Peers)
	case protocol.TypePeerAddr:
		return m.handlePeerAddr(msg)
	case protocol.TypeRelayInvite:
		return m.handleRelayInvite(msg)
	case protocol.TypeRelayJoinAck:
		return m.handleRelayJoinAck(msg)
	case protocol.TypeRelayHello:
		return m.handleRelayHello(msg, false)
	case protocol.TypeRelayHelloAck:
		return m.handleRelayHello(msg, true)
	case protocol.TypeHolePunch:
		return m.handleHolePunchSignal(msg, false)
	case protocol.TypeHolePunchAck:
		return m.handleHolePunchSignal(msg, true)
	case protocol.TypeNetworkChanged:
		// 对端网络变化：丢弃指向该 peer 的 stale link 并重新判断/拨号。
		if msg.From != "" {
			m.relayEvent("peer network changed: %s", msg.From)
			m.dropPeerLinks(msg.From)
			m.reconcilePeer(msg.From)
		}
		return nil
	case protocol.TypeError:
		return fmt.Errorf("信令错误: %s", msg.Message)
	default:
		return nil
	}
}

func (m *Manager) onAuthOK() error {
	m.mu.Lock()
	m.status.Connected = true
	m.status.LastError = ""
	m.mu.Unlock()
	if err := m.sendPeerAddr(); err != nil {
		return err
	}
	return m.send(protocol.SignalMessage{Type: protocol.TypePeersQuery})
}

func (m *Manager) sendPeerAddr() error {
	m.mu.RLock()
	addrs := append(append([]string(nil), m.localAddrs...), m.publicAddrs...)
	deviceID := m.deviceID
	natType := m.natType
	connType := m.connectionType
	m.mu.RUnlock()
	if len(addrs) == 0 {
		return nil
	}
	return m.send(protocol.SignalMessage{
		Type: protocol.TypePeerAddr, From: deviceID, DeviceID: deviceID,
		Addresses: addrs, NatType: natType, ConnectionType: connType,
	})
}

func (m *Manager) handlePeers(peers []protocol.PeerInfo) error {
	m.mu.Lock()
	m.peers = peers
	m.peerTypes = make(map[string]string, len(peers))
	peerNames := make(map[string]string, len(peers))
	names := make([]string, 0, len(peers))
	self := m.deviceID
	for _, peer := range peers {
		if peer.DeviceID == "" || peer.DeviceID == self {
			continue
		}
		names = append(names, peer.DeviceID)
		m.peerTypes[peer.DeviceID] = peer.ConnectionType
		if peer.Name != "" {
			peerNames[peer.DeviceID] = peer.Name
		} else if discovered := m.discoveredNames[peer.DeviceID]; discovered != "" {
			peerNames[peer.DeviceID] = discovered
		} else {
			peerNames[peer.DeviceID] = peer.DeviceID
		}
	}
	sort.Strings(names)
	m.status.Peers = names
	m.status.PeerTypes = m.peerTypes
	m.status.PeerNames = peerNames
	m.mu.Unlock()
	m.sendInventory()
	for _, peerID := range names {
		m.pruneStaleLinks(peerID)
		m.reconcilePeer(peerID)
	}
	return nil
}

func (m *Manager) handlePeerAddr(msg protocol.SignalMessage) error {
	if msg.From == "" {
		return nil
	}
	m.mu.RLock()
	self := m.deviceID
	m.mu.RUnlock()
	if msg.From == self {
		return nil
	}
	m.mu.Lock()
	m.discovered[msg.From] = mergeAddresses(msg.Addresses, nil)
	if msg.Name != "" {
		m.discoveredNames[msg.From] = msg.Name
	}
	if m.status.PeerNames != nil && m.status.PeerNames[msg.From] == "" {
		m.status.PeerNames[msg.From] = msg.Name
	}
	m.mu.Unlock()
	m.pruneStaleLinks(msg.From)
	m.reconcilePeer(msg.From)
	return nil
}

func (m *Manager) sendInventory() {
	m.mu.RLock()
	md5s := make([]string, 0, len(m.allowed))
	for md5 := range m.allowed {
		md5s = append(md5s, md5)
	}
	deviceID := m.deviceID
	connectionType := m.connectionType
	m.mu.RUnlock()
	sort.Strings(md5s)
	if len(md5s) > 5000 {
		md5s = md5s[:5000]
	}
	_ = m.send(protocol.SignalMessage{
		Type: protocol.TypeInventory, DeviceID: deviceID,
		MD5s: md5s, ConnectionType: connectionType,
	})
}

func contains(values []string, target string) bool {
	for _, value := range values {
		if strings.EqualFold(value, target) {
			return true
		}
	}
	return false
}
