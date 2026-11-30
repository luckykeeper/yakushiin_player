package core

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"noaHandler/p2p/discovery"
	"noaHandler/p2p/holepunch"
	"noaHandler/p2p/identity"
	"noaHandler/p2p/linkauth"
	"noaHandler/p2p/nat"
	"noaHandler/p2p/quic"
	"noaHandler/p2p/session"
	stunlist "noaHandler/p2p/stun"
	"noaHandler/p2p/transport"
)

type connKind int

const (
	connKindNone connKind = iota
	connKindTCPLAN
	connKindQUICLAN
	connKindTCPWAN
	connKindQUICWAN
	connKindUDPPunch
	connKindRelay
)

var directKinds = []connKind{connKindTCPLAN, connKindQUICLAN, connKindTCPWAN, connKindQUICWAN}

var kindPriority = map[connKind]int{
	connKindTCPLAN:   10,
	connKindQUICLAN:  20,
	connKindTCPWAN:   30,
	connKindQUICWAN:  40,
	connKindUDPPunch: 45,
	connKindRelay:    50,
}

var kindName = map[connKind]string{
	connKindTCPLAN:   "tcp_lan",
	connKindQUICLAN:  "quic_lan",
	connKindTCPWAN:   "tcp_wan",
	connKindQUICWAN:  "quic_wan",
	connKindUDPPunch: "打洞udp",
	connKindRelay:    "wss_relay",
}

func priority(kind connKind) int {
	if value, ok := kindPriority[kind]; ok {
		return value
	}
	return 1000
}

func kindString(kind connKind) string {
	return kindName[kind]
}

func kindFromString(value string) connKind {
	for kind, name := range kindName {
		if name == value {
			return kind
		}
	}
	return connKindNone
}

type linkRole int

const (
	linkInitiator linkRole = iota
	linkResponder
)

type linkStats struct {
	BytesSent  int64
	BytesRecv  int64
	LastActive time.Time
}

type countedConn struct {
	net.Conn
	mu    *sync.Mutex
	stats *linkStats
}

func (c *countedConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	c.mu.Lock()
	c.stats.BytesRecv += int64(n)
	c.stats.LastActive = time.Now()
	c.mu.Unlock()
	return n, err
}

func (c *countedConn) Write(b []byte) (int, error) {
	n, err := c.Conn.Write(b)
	c.mu.Lock()
	c.stats.BytesSent += int64(n)
	c.stats.LastActive = time.Now()
	c.mu.Unlock()
	return n, err
}

type peerLink struct {
	peerID string
	kind   connKind
	raw    net.Conn
	framed *session.Connection
	role   linkRole
	stats  *linkStats
	mu     *sync.Mutex
	once   sync.Once
}

func newPeerLink(peerID string, kind connKind, raw net.Conn) *peerLink {
	mu := &sync.Mutex{}
	stats := &linkStats{LastActive: time.Now()}
	counted := &countedConn{Conn: raw, mu: mu, stats: stats}
	return &peerLink{
		peerID: peerID,
		kind:   kind,
		raw:    counted,
		framed: session.NewConnection(counted, counted, counted.Close),
		stats:  stats,
		mu:     mu,
	}
}

func (l *peerLink) snapshot() linkStats {
	l.mu.Lock()
	defer l.mu.Unlock()
	return linkStats{BytesSent: l.stats.BytesSent, BytesRecv: l.stats.BytesRecv, LastActive: l.stats.LastActive}
}

func (l *peerLink) Close() error {
	var err error
	l.once.Do(func() { err = l.raw.Close() })
	return err
}

type peerState struct {
	mu       sync.Mutex
	attempt  uint64
	cancel   context.CancelFunc
	failures map[connKind]int
	nextTry  map[connKind]time.Time
}

var backoffSteps = []time.Duration{
	time.Second, time.Second, 2 * time.Second, 4 * time.Second, 4 * time.Second,
	8 * time.Second, 8 * time.Second, 16 * time.Second, 64 * time.Second,
}

func backoffDelay(failures int) time.Duration {
	if failures <= 0 {
		return 0
	}
	if failures > len(backoffSteps) {
		failures = len(backoffSteps)
	}
	return backoffSteps[failures-1]
}

type peerConnector interface {
	dialTCP(context.Context, string, int) (net.Conn, error)
	dialQUIC(context.Context, string, *identity.Identity) (net.Conn, error)
	dialHolePunch(context.Context, string) (net.Conn, error)
	dialRelay(context.Context, string) (net.Conn, error)
}

type managerConnector struct{ m *Manager }

func (c *managerConnector) dialTCP(ctx context.Context, address string, port int) (net.Conn, error) {
	return transport.DialTCP(ctx, address, port)
}

func (c *managerConnector) dialQUIC(ctx context.Context, address string, ident *identity.Identity) (net.Conn, error) {
	return quic.Dial(ctx, address, ident)
}

func (c *managerConnector) dialHolePunch(ctx context.Context, peerID string) (net.Conn, error) {
	m := c.m
	m.mu.RLock()
	port := m.port
	localNat := m.natInfo
	peer := m.peerEndpointsLocked(peerID)
	m.mu.RUnlock()
	// 可打洞性门控：两端 NAT 组合理论不可能时直接跳过，避免 84 socket 无效尝试。
	if !nat.PunchPair(localNat.Type, peer.Nat.Type) {
		m.relayEvent("skip holepunch: local=%s peer=%s unpunchable", nat.Classify(localNat), nat.Classify(peer.Nat))
		return nil, fmt.Errorf("NAT 组合不可打洞: local=%s peer=%s", nat.Classify(localNat), nat.Classify(peer.Nat))
	}
	exchange := func(ctx context.Context, data map[string]any) (map[string]any, error) {
		return m.exchangeHolePunch(ctx, peerID, data)
	}
	onEvent := func(ev holepunch.Event) {
		m.mu.Lock()
		m.lastHolePunch = ev
		m.holePunchEvents = append(m.holePunchEvents, ev)
		if len(m.holePunchEvents) > 24 {
			m.holePunchEvents = append([]holepunch.Event(nil), m.holePunchEvents[len(m.holePunchEvents)-24:]...)
		}
		m.mu.Unlock()
	}
	conn, err := holepunch.UDPWithEvent(ctx, port, localNat, peer, exchange, onEvent)
	if err == nil {
		return conn, nil
	}
	return holepunch.TCPWithEvent(ctx, port, localNat, peer, exchange, onEvent)
}

func (c *managerConnector) dialRelay(_ context.Context, peerID string) (net.Conn, error) {
	return c.m.RequestRelay(peerID)
}

type candidate struct {
	address string
	kind    connKind
}

func isLANAddress(address string) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(address))
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
}

func mergeAddresses(primary, extra []string) []string {
	out := make([]string, 0, len(primary)+len(extra))
	seen := make(map[string]bool, len(primary)+len(extra))
	add := func(values []string) {
		for _, raw := range values {
			addr := strings.TrimSpace(raw)
			if addr == "" {
				continue
			}
			host, portStr, err := net.SplitHostPort(addr)
			if err != nil || host == "" {
				continue
			}
			port, err := strconv.Atoi(portStr)
			if err != nil || port <= 0 || port > 65535 {
				continue
			}
			if ip := net.ParseIP(host); ip != nil && (ip.IsUnspecified() || ip.IsLoopback()) {
				continue
			}
			key := strings.ToLower(addr)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, addr)
		}
	}
	add(primary)
	add(extra)
	return out
}

func buildCandidates(addresses []string) []candidate {
	out := make([]candidate, 0, len(addresses)*2)
	seen := make(map[string]bool, len(addresses)*2)
	for _, addr := range mergeAddresses(addresses, nil) {
		base, quicKind := connKindTCPWAN, connKindQUICWAN
		if isLANAddress(addr) {
			base, quicKind = connKindTCPLAN, connKindQUICLAN
		}
		for _, kind := range []connKind{base, quicKind} {
			key := fmt.Sprintf("%d/%s", kind, addr)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, candidate{address: addr, kind: kind})
		}
	}
	return out
}

// ipSetChanged 比较本地 IP 集合是否变化（含接口增删）。首次（old 为空）不算变化。
func ipSetChanged(old, cur []net.IP) bool {
	if len(old) == 0 {
		return false
	}
	if len(old) != len(cur) {
		return true
	}
	set := make(map[string]bool, len(old))
	for _, ip := range old {
		if ip != nil {
			set[ip.String()] = true
		}
	}
	for _, ip := range cur {
		if ip == nil || !set[ip.String()] {
			return true
		}
	}
	return false
}

func addressesForIPs(ips []net.IP, port int) []string {
	if port <= 0 {
		return nil
	}
	out := make([]string, 0, len(ips))
	seen := make(map[string]bool, len(ips))
	for _, ip := range ips {
		if ip == nil {
			continue
		}
		addr := net.JoinHostPort(ip.String(), strconv.Itoa(port))
		if seen[addr] {
			continue
		}
		seen[addr] = true
		out = append(out, addr)
	}
	return out
}

func (m *Manager) stateFor(peerID string) *peerState {
	m.mu.Lock()
	defer m.mu.Unlock()
	state := m.states[peerID]
	if state == nil {
		state = &peerState{
			failures: make(map[connKind]int),
			nextTry:  make(map[connKind]time.Time),
		}
		m.states[peerID] = state
	}
	return state
}

func (m *Manager) linkKind(peerID string) connKind {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if link := m.links[peerID]; link != nil {
		return link.kind
	}
	return connKindNone
}

func normalizeEndpoint(raw string) string {
	value := strings.TrimSpace(raw)
	if i := strings.Index(value, "://"); i >= 0 {
		value = value[i+3:]
	}
	host, port, err := net.SplitHostPort(value)
	if err != nil {
		return strings.ToLower(value)
	}
	if ip := net.ParseIP(host); ip != nil {
		host = ip.String()
	}
	return net.JoinHostPort(strings.ToLower(host), port)
}

func (m *Manager) bestKindLocked(peerID string) connKind {
	if link := m.links[peerID]; link != nil {
		return link.kind
	}
	if link := m.relayLinks[peerID]; link != nil {
		return link.kind
	}
	return connKindNone
}

// connectionTypeFromLinksLocked 始终按当前真实链路计算连接方式，
// 避免散落的赋值点在链路关闭后留下陈旧状态（如 links 为空却显示 wss_relay/quic_wan）。
func (m *Manager) connectionTypeFromLinksLocked() string {
	best := connKindNone
	consider := func(kind connKind) {
		if kind == connKindNone {
			return
		}
		if best == connKindNone || priority(kind) < priority(best) {
			best = kind
		}
	}
	for _, link := range m.links {
		consider(link.kind)
	}
	for _, link := range m.relayLinks {
		consider(link.kind)
	}
	for _, link := range m.inbound {
		consider(link.kind)
	}
	if best == connKindNone {
		return ""
	}
	return kindString(best)
}

func (m *Manager) refreshConnectionTypeLocked() {
	current := m.connectionTypeFromLinksLocked()
	if current == "" {
		m.connectionType = ""
		m.status.ConnectionType = ""
		return
	}
	m.connectionType = current
	m.status.ConnectionType = current
}

func (m *Manager) pruneStaleLinks(peerID string) {
	if peerID == "" {
		return
	}
	candidates := m.candidatesFor(peerID)
	allowed := make(map[string]bool, len(candidates))
	for _, cand := range candidates {
		allowed[normalizeEndpoint(cand.address)] = true
	}
	m.mu.Lock()
	link := m.links[peerID]
	stale := false
	if link != nil && link.kind != connKindRelay && link.raw != nil && link.raw.RemoteAddr() != nil {
		remote := normalizeEndpoint(link.raw.RemoteAddr().String())
		if remote != "" && !allowed[remote] {
			stale = true
			delete(m.links, peerID)
		}
	}
	if stale {
		best := m.bestKindLocked(peerID)
		if m.status.PeerTypes != nil {
			if best == connKindNone {
				delete(m.status.PeerTypes, peerID)
			} else {
				m.status.PeerTypes[peerID] = kindString(best)
			}
		}
		m.refreshConnectionTypeLocked()
	}
	m.mu.Unlock()
	if stale {
		_ = link.Close()
		m.sendInventory()
	}
}

func (m *Manager) inBackoff(state *peerState, kind connKind, now time.Time) bool {
	state.mu.Lock()
	defer state.mu.Unlock()
	next := state.nextTry[kind]
	return !next.IsZero() && now.Before(next)
}

func (m *Manager) recordFailure(state *peerState, kind connKind) {
	state.mu.Lock()
	defer state.mu.Unlock()
	state.failures[kind]++
	state.nextTry[kind] = time.Now().Add(backoffDelay(state.failures[kind]))
}

func (m *Manager) candidatesFor(peerID string) []candidate {
	m.mu.RLock()
	var addresses []string
	for _, peer := range m.peers {
		if peer.DeviceID == peerID {
			addresses = append(addresses, peer.Addresses...)
			break
		}
	}
	addresses = mergeAddresses(addresses, m.discovered[peerID])
	m.mu.RUnlock()
	return buildCandidates(addresses)
}

func parseNatType(raw string) nat.NATType {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "open":
		return nat.OpenInternet
	case "nopat":
		return nat.NoPAT
	case "full-cone":
		return nat.FullCone
	case "restricted":
		return nat.Restricted
	case "port-restricted":
		return nat.PortRestricted
	case "easy-inc":
		return nat.SymmetricEasyInc
	case "easy-dec":
		return nat.SymmetricEasyDec
	case "symmetric":
		return nat.Symmetric
	case "sym-udp-firewall":
		return nat.SymUdpFirewall
	default:
		return nat.Unknown
	}
}

func parseEndpointAddresses(addresses []string) ([]holepunch.Endpoint, []holepunch.Endpoint) {
	var udp, tcp []holepunch.Endpoint
	seenUDP := make(map[string]bool)
	seenTCP := make(map[string]bool)
	for _, raw := range addresses {
		value := strings.TrimSpace(raw)
		if i := strings.Index(value, "://"); i >= 0 {
			value = value[i+3:]
		}
		host, portStr, err := net.SplitHostPort(value)
		if err != nil {
			continue
		}
		port, err := strconv.Atoi(portStr)
		if err != nil || port <= 0 || port > 65535 {
			continue
		}
		ip := net.ParseIP(host)
		if ip == nil || ip.IsUnspecified() {
			continue
		}
		udpKey := ip.String() + ":" + portStr
		if !seenUDP[udpKey] {
			seenUDP[udpKey] = true
			udp = append(udp, holepunch.Endpoint{IP: ip, Port: port})
		}
		if strings.Contains(strings.ToLower(raw), "tcp") {
			tcpKey := udpKey
			if !seenTCP[tcpKey] {
				seenTCP[tcpKey] = true
				tcp = append(tcp, holepunch.Endpoint{IP: ip, Port: port})
			}
		}
	}
	return udp, tcp
}

func (m *Manager) peerEndpointsLocked(peerID string) holepunch.PeerEndpoints {
	addresses := append([]string(nil), m.discovered[peerID]...)
	natType := ""
	for _, peer := range m.peers {
		if peer.DeviceID == peerID {
			addresses = append(addresses, peer.Addresses...)
			natType = peer.NatType
			break
		}
	}
	udp, tcp := parseEndpointAddresses(addresses)
	if len(tcp) == 0 {
		tcp = append(tcp, udp...)
	}
	return holepunch.PeerEndpoints{UDP: udp, TCP: tcp, Nat: nat.Info{Type: parseNatType(natType)}}
}

func (m *Manager) reconcilePeer(peerID string) {
	if peerID == "" {
		return
	}
	m.mu.RLock()
	self := m.deviceID
	ctx := m.ctx
	m.mu.RUnlock()
	if peerID == self || ctx == nil {
		return
	}
	state := m.stateFor(peerID)
	state.mu.Lock()
	if state.cancel != nil {
		state.cancel()
	}
	dialCtx, cancel := context.WithCancel(ctx)
	state.cancel = cancel
	state.attempt++
	attempt := state.attempt
	state.mu.Unlock()
	candidates := m.candidatesFor(peerID)
	go m.dialBuckets(dialCtx, attempt, peerID, state, candidates)
}

func (m *Manager) dialOne(ctx context.Context, peerID string, cand candidate) (*peerLink, error) {
	var raw net.Conn
	var err error
	switch cand.kind {
	case connKindTCPLAN, connKindTCPWAN:
		m.mu.RLock()
		port := m.port
		m.mu.RUnlock()
		raw, err = m.dialer.dialTCP(ctx, cand.address, port)
	case connKindQUICLAN, connKindQUICWAN:
		m.mu.RLock()
		ident := m.identity
		m.mu.RUnlock()
		raw, err = m.dialer.dialQUIC(ctx, cand.address, ident)
	default:
		return nil, fmt.Errorf("不支持的直连类型: %d", cand.kind)
	}
	if err != nil {
		return nil, err
	}
	m.mu.RLock()
	ident := m.identity
	m.mu.RUnlock()
	if ident != nil {
		authedPeer, err := linkauth.Client(raw, ident, peerID)
		if err != nil {
			_ = raw.Close()
			return nil, fmt.Errorf("链路认证失败: %w", err)
		}
		if authedPeer != peerID {
			_ = raw.Close()
			return nil, fmt.Errorf("链路对端不匹配: %s", authedPeer)
		}
	}
	return newPeerLink(peerID, cand.kind, raw), nil
}

type dialResult struct {
	link *peerLink
	err  error
}

func (m *Manager) dialBucket(ctx context.Context, peerID string, kind connKind, candidates []candidate) (*peerLink, error) {
	bucketCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	results := make(chan dialResult, len(candidates))
	for _, cand := range candidates {
		go func(c candidate) {
			link, err := m.dialOne(bucketCtx, peerID, c)
			results <- dialResult{link: link, err: err}
		}(cand)
	}
	var firstErr error
	for i := 0; i < len(candidates); i++ {
		result := <-results
		if result.err == nil {
			cancel()
			go func(remaining int) {
				for j := 0; j < remaining; j++ {
					late := <-results
					if late.link != nil {
						_ = late.link.Close()
					}
				}
			}(len(candidates) - i - 1)
			return result.link, nil
		}
		if firstErr == nil {
			firstErr = result.err
		}
	}
	return nil, firstErr
}

func (m *Manager) installLink(peerID string, link *peerLink) {
	m.mu.Lock()
	old := m.links[peerID]
	if old != nil && priority(old.kind) <= priority(link.kind) {
		m.mu.Unlock()
		_ = link.Close()
		return
	}
	m.links[peerID] = link
	delete(m.relayLinks, peerID)
	m.connectionType = kindString(link.kind)
	m.status.ConnectionType = kindString(link.kind)
	state := m.states[peerID]
	m.mu.Unlock()
	if state != nil {
		state.mu.Lock()
		state.failures = make(map[connKind]int)
		state.nextTry = make(map[connKind]time.Time)
		state.mu.Unlock()
	}
	if old != nil {
		_ = old.Close()
	}
	m.sendInventory()
}

func (m *Manager) dropLink(link *peerLink) {
	if link == nil {
		return
	}
	m.mu.Lock()
	if m.links[link.peerID] == link {
		delete(m.links, link.peerID)
	}
	if m.relayLinks[link.peerID] == link {
		delete(m.relayLinks, link.peerID)
	}
	m.refreshConnectionTypeLocked()
	m.mu.Unlock()
	_ = link.Close()
}

// dropPeerLinks 删除并关闭某个 peer 的所有链路，用于网络变化后清理失效链路，
// 避免 stale link 阻碍重新拨号（dialBuckets 看到已有 link 会跳过直连尝试）。
func (m *Manager) dropPeerLinks(peerID string) {
	m.mu.Lock()
	links := make([]*peerLink, 0, 3)
	if link := m.links[peerID]; link != nil {
		links = append(links, link)
		delete(m.links, peerID)
	}
	if link := m.relayLinks[peerID]; link != nil {
		links = append(links, link)
		delete(m.relayLinks, peerID)
	}
	kept := m.inbound[:0]
	for _, link := range m.inbound {
		if link != nil && link.peerID == peerID {
			links = append(links, link)
			continue
		}
		kept = append(kept, link)
	}
	m.inbound = kept
	m.refreshConnectionTypeLocked()
	m.mu.Unlock()
	for _, link := range links {
		_ = link.Close()
	}
}

func currentAttempt(state *peerState, attempt uint64) bool {
	state.mu.Lock()
	defer state.mu.Unlock()
	return state.attempt == attempt
}

func (m *Manager) dialBuckets(ctx context.Context, attempt uint64, peerID string, state *peerState, candidates []candidate) {
	current := m.linkKind(peerID)
	for _, kind := range directKinds {
		if kind == connKindUDPPunch {
			continue
		}
		if ctx.Err() != nil || !currentAttempt(state, attempt) {
			return
		}
		if current != connKindNone && priority(current) <= priority(kind) {
			return
		}
		bucket := make([]candidate, 0, len(candidates))
		for _, cand := range candidates {
			if cand.kind == kind {
				bucket = append(bucket, cand)
			}
		}
		if len(bucket) == 0 || m.inBackoff(state, kind, time.Now()) {
			continue
		}
		link, err := m.dialBucket(ctx, peerID, kind, bucket)
		if err != nil {
			m.recordFailure(state, kind)
			continue
		}
		if ctx.Err() != nil || !currentAttempt(state, attempt) {
			_ = link.Close()
			return
		}
		m.installLink(peerID, link)
		return
	}
	if current == connKindNone || priority(current) > priority(connKindUDPPunch) {
		if !m.inBackoff(state, connKindUDPPunch, time.Now()) {
			raw, err := m.dialer.dialHolePunch(ctx, peerID)
			if err != nil {
				m.recordFailure(state, connKindUDPPunch)
			} else {
				link := newPeerLink(peerID, connKindUDPPunch, raw)
				if ctx.Err() != nil || !currentAttempt(state, attempt) {
					_ = link.Close()
					return
				}
				m.installLink(peerID, link)
				return
			}
		}
	}
	current = m.linkKind(peerID)
	m.mu.RLock()
	self := m.deviceID
	m.mu.RUnlock()
	if self > peerID && (current == connKindNone || priority(current) > priority(connKindRelay)) {
		if m.inBackoff(state, connKindRelay, time.Now()) {
			return
		}
		raw, err := m.dialer.dialRelay(ctx, peerID)
		if err != nil {
			m.relayEvent("dialRelay failed: %v", err)
			m.recordFailure(state, connKindRelay)
			return
		}
		link := newPeerLink(peerID, connKindRelay, raw)
		// relay 握手涉及多次信令往返、耗时较长，期间 20s 周期重试可能推进
		// attempt 并取消 dialCtx。这里不能因 attempt 变化丢弃已建立的 relay
		// link，否则会陷入"每次即将连通就被掐掉"的循环。installLink 内部已
		// 按优先级处理重复安装，直接交给它即可。
		best := m.linkKind(peerID)
		if best != connKindNone && priority(best) <= priority(connKindRelay) {
			m.relayEvent("relay link skipped: better link %s exists", kindString(best))
			_ = link.Close()
			return
		}
		m.relayEvent("relay link installed peer=%s", peerID)
		m.installLink(peerID, link)
	}
}

func (m *Manager) startListeners(ctx context.Context, gen uint64) {
	m.mu.RLock()
	port := m.port
	m.mu.RUnlock()
	tcpLn, err := transport.ListenTCP(port)
	if err != nil {
		m.markError(fmt.Errorf("TCP 监听失败: %w", err))
	} else {
		m.mu.Lock()
		m.tcpLn = tcpLn
		m.mu.Unlock()
		go m.acceptTCP(tcpLn, gen)
	}
	quicLn, err := quic.Listen(port, m.identity)
	if err != nil {
		m.markError(fmt.Errorf("QUIC 监听失败: %w", err))
	} else {
		m.mu.Lock()
		m.quicLn = quicLn
		m.mu.Unlock()
		go m.acceptQUIC(ctx, quicLn, gen)
	}
}

func (m *Manager) acceptTCP(ln net.Listener, gen uint64) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		m.mu.RLock()
		active := m.gen == gen
		m.mu.RUnlock()
		if !active {
			_ = conn.Close()
			return
		}
		m.handleInbound(conn, conn.RemoteAddr(), false)
	}
}

func (m *Manager) acceptQUIC(ctx context.Context, ln *quic.Listener, gen uint64) {
	for {
		conn, err := ln.Accept(ctx)
		if err != nil {
			return
		}
		m.mu.RLock()
		active := m.gen == gen
		m.mu.RUnlock()
		if !active {
			_ = conn.Close()
			return
		}
		m.handleInbound(conn, conn.RemoteAddr(), true)
	}
}

func (m *Manager) isSelfAddress(addr net.Addr) bool {
	if addr == nil {
		return false
	}
	host, portStr, err := net.SplitHostPort(addr.String())
	if err != nil {
		return false
	}
	port, err := strconv.Atoi(portStr)
	if err != nil {
		return false
	}
	m.mu.RLock()
	localPort := m.port
	locals := m.localIPs
	m.mu.RUnlock()
	if port != localPort {
		return false
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	for _, local := range locals {
		if local.Equal(ip) {
			return true
		}
	}
	return false
}

func (m *Manager) handleInbound(raw net.Conn, remote net.Addr, isQUIC bool) {
	if m.isSelfAddress(remote) {
		_ = raw.Close()
		return
	}
	if remote != nil {
		host, _, err := net.SplitHostPort(remote.String())
		if err == nil {
			if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
				_ = raw.Close()
				return
			}
		}
	}
	kind := connKindTCPWAN
	if isQUIC {
		kind = connKindQUICWAN
	}
	if remote != nil && isLANAddrString(remote.String()) {
		if isQUIC {
			kind = connKindQUICLAN
		} else {
			kind = connKindTCPLAN
		}
	}
	m.mu.RLock()
	ident := m.identity
	m.mu.RUnlock()
	if ident == nil {
		_ = raw.Close()
		return
	}
	peerID, err := linkauth.Server(raw, ident)
	if err != nil {
		_ = raw.Close()
		return
	}
	link := newPeerLink(peerID, kind, raw)
	link.role = linkResponder
	m.markInboundKind(peerID, kind)
	m.mu.Lock()
	svc := m.fileSvc
	m.inbound = append(m.inbound, link)
	m.mu.Unlock()
	if svc == nil {
		_ = link.Close()
		return
	}
	go func() {
		_ = svc.Serve(link.framed, func(peerID string) {
			m.markInboundKind(peerID, link.kind)
		})
	}()
}

func isLANAddrString(address string) bool {
	return isLANAddress(address)
}

func (m *Manager) markInboundKind(peerID string, kind connKind) {
	if peerID == "" || kind == connKindNone {
		return
	}
	m.mu.Lock()
	self := m.deviceID
	if peerID == self {
		m.mu.Unlock()
		return
	}
	if m.status.PeerTypes == nil {
		m.status.PeerTypes = make(map[string]string)
	}
	if m.status.PeerNames == nil {
		m.status.PeerNames = make(map[string]string)
	}
	m.status.PeerTypes[peerID] = kindString(kind)
	name := m.discoveredNames[peerID]
	if name == "" {
		for _, peer := range m.peers {
			if peer.DeviceID == peerID && peer.Name != "" {
				name = peer.Name
				break
			}
		}
	}
	if name == "" {
		name = peerID
	}
	m.status.PeerNames[peerID] = name
	current := kindFromString(m.status.ConnectionType)
	if current == connKindNone || priority(kind) <= priority(current) {
		m.connectionType = kindString(kind)
		m.status.ConnectionType = kindString(kind)
	}
	m.mu.Unlock()
	m.sendInventory()
}

func (m *Manager) startDiscovery(ctx context.Context, gen uint64) {
	m.mu.RLock()
	announcement := discovery.Announce{
		DeviceID:        m.deviceID,
		Name:            m.deviceName,
		Addresses:       mergeAddresses(append(append([]string(nil), m.localAddrs...), m.publicAddrs...), nil),
		InstanceID:      time.Now().UnixNano(),
		ProtocolVersion: discovery.ProtocolVersion,
	}
	m.mu.RUnlock()
	manager, err := discovery.Start(announcement, func(found discovery.Announce) {
		m.mu.RLock()
		active := m.gen == gen && m.ctx == ctx
		m.mu.RUnlock()
		if !active {
			return
		}
		m.onDiscoveryPeer(found)
	})
	if err != nil {
		m.markError(fmt.Errorf("本地发现启动失败: %w", err))
		return
	}
	m.mu.Lock()
	if m.gen != gen {
		m.mu.Unlock()
		manager.Stop()
		return
	}
	m.discovery = manager
	m.mu.Unlock()
}

func (m *Manager) onDiscoveryPeer(found discovery.Announce) {
	if found.DeviceID == "" {
		return
	}
	m.mu.RLock()
	self := m.deviceID
	m.mu.RUnlock()
	if found.DeviceID == self {
		return
	}
	m.mu.Lock()
	m.discovered[found.DeviceID] = mergeAddresses(found.Addresses, m.discovered[found.DeviceID])
	if found.Name != "" {
		m.discoveredNames[found.DeviceID] = found.Name
		if m.status.PeerNames == nil {
			m.status.PeerNames = make(map[string]string)
		}
		if m.status.PeerNames[found.DeviceID] == "" {
			m.status.PeerNames[found.DeviceID] = found.Name
		}
	}
	m.mu.Unlock()
	m.reconcilePeer(found.DeviceID)
}

func (m *Manager) detectNAT(ctx context.Context, gen uint64) {
	m.mu.RLock()
	port := m.port
	m.mu.RUnlock()
	info := nat.Detect(ctx, stunlist.Servers())
	mappings := nat.MapPorts(ctx, port)
	m.mu.Lock()
	if m.gen != gen {
		m.mu.Unlock()
		return
	}
	m.natType = nat.Classify(info)
	m.natInfo = info
	m.publicAddrs = mergeAddresses(buildPublicAddrs(mappings), buildNatMappedAddrs(info))
	peers := make([]string, 0, len(m.peers))
	for _, peer := range m.peers {
		if peer.DeviceID != "" && peer.DeviceID != m.deviceID {
			peers = append(peers, peer.DeviceID)
		}
	}
	m.mu.Unlock()
	m.sendPeerAddr()
	// NAT 重测后对所有 peer 重判打洞可行性并重新拨号，
	// 让网络变化后能按新 NAT 类型建立直连。
	for _, peerID := range peers {
		m.reconcilePeer(peerID)
	}
}

func buildNatMappedAddrs(info nat.Info) []string {
	out := make([]string, 0, len(info.MappedPorts))
	if info.PublicIP == nil {
		return out
	}
	ip := info.PublicIP.String()
	for _, port := range info.MappedPorts {
		if port <= 0 || port > 65535 {
			continue
		}
		out = append(out, net.JoinHostPort(ip, strconv.Itoa(port)))
	}
	return out
}

func buildPublicAddrs(mappings []nat.Mapping) []string {
	out := make([]string, 0, len(mappings))
	seen := make(map[string]bool, len(mappings))
	for _, mapping := range mappings {
		if mapping.ExternalPort <= 0 || mapping.ExternalIP == nil {
			continue
		}
		addr := net.JoinHostPort(mapping.ExternalIP.String(), strconv.Itoa(mapping.ExternalPort))
		if seen[addr] {
			continue
		}
		seen[addr] = true
		out = append(out, addr)
	}
	return out
}
