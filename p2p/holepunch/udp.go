package holepunch

import (
	"context"
	"errors"
	"math/rand"
	"net"
	"sync"
	"time"

	"noaHandler/p2p/nat"
	stunlist "noaHandler/p2p/stun"
)

// stunServers 可注入：生产使用真实 STUN 列表；loopback/单元测试注入空列表，
// 避免无外网 UDP 环境下 MapSocket 耗满预算拖垮打洞（CI 偶发超时）。
var stunServers = stunlist.Servers

func udpPunch(ctx context.Context, localPort int, localNat nat.Info, peer PeerEndpoints, exchange func(context.Context, map[string]any) (map[string]any, error), onEvent func(Event)) (net.Conn, error) {
	if exchange == nil {
		return nil, errNilExchange
	}
	if ctx == nil {
		return nil, errors.New("holepunch: nil context")
	}
	tid := randomTID()
	strategy := chooseStrategy(localNat.Type, peer.Nat.Type)
	emit := func(success bool, detail, mapped, remote string) {
		emitEvent(onEvent, Event{
			Protocol:    protocolUDP,
			Strategy:    strategy.String(),
			TID:         tid,
			LocalMapped: mapped,
			Remote:      remote,
			Success:     success,
			Detail:      detail,
		})
	}
	socketCount := 1
	switch strategy {
	case stratSymToCone, stratHardSym:
		socketCount = symSocketCount
	case stratEasySymToEasySym:
		socketCount = easySymSocketCount
	}
	conns, bound := bindPunchSockets(strategy, socketCount, localPort)
	if len(conns) == 0 {
		emit(false, "bind failed", "", "")
		return nil, errors.New("holepunch: udp bind failed")
	}
	mapped := nat.MapSocket(ctx, conns[0], stunServers())
	local := make([]Endpoint, 0, 2)
	localMapped := ""
	base := bound[0]
	if mapped.Port > 0 {
		local = append(local, Endpoint{IP: mapped.IP, Port: mapped.Port})
		localMapped = endpointString(local[0])
		base = mapped.Port
	}
	local = append(local, Endpoint{IP: net.IPv4zero, Port: bound[0]})
	if localMapped == "" {
		localMapped = endpointString(local[len(local)-1])
	}
	emit(false, "start", localMapped, "")
	req := helloRequest(tid, localNat, local, nil, base, bound)
	resp, err := exchange(ctx, req)
	if err != nil {
		closeConns(conns)
		emit(false, "hello failed", localMapped, "")
		return nil, err
	}
	pi := parsePeerInfo(resp)
	peerTID := pi.tid
	if peerTID == 0 {
		peerTID = tid
	}
	targets := buildTargets(strategy, peer.UDP, pi, peer.Nat)
	if len(targets) == 0 {
		closeConns(conns)
		emit(false, "no targets", localMapped, "")
		return nil, errors.New("holepunch: no udp targets")
	}
	if _, err = exchange(ctx, map[string]any{KeyAction: ActionStart, KeyTID: tid}); err != nil {
		closeConns(conns)
		emit(false, "start exchange failed", localMapped, "")
		return nil, err
	}
	return punchUDP(ctx, conns, targets, tid, peerTID, strategy.String(), localMapped, onEvent)
}

func socketPorts(strategy udpStrategy, localPort int, localNat nat.Info, peer PeerEndpoints, base int) []int {
	rng := rand.New(rand.NewSource(time.Now().UnixNano() ^ int64(randomTID())))
	switch strategy {
	case stratSymToCone:
		if isEasySym(localNat.Type) {
			return withBase(easySymPredict(base, easySymSpan), localPort, symSocketCount)
		}
		return withBase(shuffledPorts(rng, symSocketCount), localPort, symSocketCount)
	case stratEasySymToEasySym:
		return withBase(consecutivePorts(localPort, easySymSocketCount), localPort, easySymSocketCount)
	case stratHardSym:
		return withBase(shuffledPorts(rng, symSocketCount), localPort, symSocketCount)
	default:
		return []int{localPort}
	}
}

func bindSockets(hints []int) ([]*net.UDPConn, []int) {
	var conns []*net.UDPConn
	var ports []int
	seen := map[int]bool{}
	for _, p := range hints {
		if p < 1 || p > 65535 || seen[p] {
			continue
		}
		c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: p})
		if err != nil {
			continue
		}
		seen[p] = true
		conns = append(conns, c)
		ports = append(ports, c.LocalAddr().(*net.UDPAddr).Port)
	}
	return conns, ports
}

func bindPunchSockets(strategy udpStrategy, count int, avoid int) ([]*net.UDPConn, []int) {
	if count < 1 {
		count = 1
	}
	if strategy == stratConeToCone || strategy == stratConeToSym {
		if avoid > 0 && avoid != 21028 {
			conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: avoid})
			if err == nil {
				return []*net.UDPConn{conn}, []int{conn.LocalAddr().(*net.UDPAddr).Port}
			}
		}
		conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: 0})
		if err != nil {
			return nil, nil
		}
		return []*net.UDPConn{conn}, []int{conn.LocalAddr().(*net.UDPAddr).Port}
	}
	for start := avoid + 1; start <= 65535-count; start++ {
		if start == avoid || start == 21028 {
			continue
		}
		conns, ports := bindRange(start, count)
		if len(conns) == count {
			return conns, ports
		}
	}
	return nil, nil
}

func bindRange(start, count int) ([]*net.UDPConn, []int) {
	conns := make([]*net.UDPConn, 0, count)
	ports := make([]int, 0, count)
	for i := 0; i < count; i++ {
		conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: start + i})
		if err != nil {
			closeConns(conns)
			return nil, nil
		}
		conns = append(conns, conn)
		ports = append(ports, conn.LocalAddr().(*net.UDPAddr).Port)
	}
	return conns, ports
}

func closeConns(conns []*net.UDPConn) {
	for _, c := range conns {
		_ = c.Close()
	}
}

func targetIPs(list []Endpoint, fallback net.IP) []net.IP {
	var out []net.IP
	seen := map[string]bool{}
	add := func(ip net.IP) {
		if ip == nil {
			return
		}
		if v4 := ip.To4(); v4 != nil {
			ip = v4
		}
		key := ip.String()
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, append(net.IP(nil), ip...))
	}
	for _, e := range list {
		add(e.IP)
	}
	add(fallback)
	return out
}

func buildTargets(strategy udpStrategy, peerUDP []Endpoint, pi peerInfo, peerNat nat.Info) []*net.UDPAddr {
	ips := targetIPs(peerUDP, pi.ip)
	if len(ips) == 0 {
		return nil
	}
	ports := make([]int, 0, maxTargets)
	seen := map[int]bool{}
	add := func(p int) {
		if p < 1 || p > 65535 || seen[p] {
			return
		}
		seen[p] = true
		ports = append(ports, p)
	}
	for _, e := range peerUDP {
		add(e.Port)
	}
	switch strategy {
	case stratEasySymToEasySym, stratConeToSym:
		if pi.base > 0 {
			for _, p := range easySymPredict(pi.base, easySymPairSpan) {
				add(p)
			}
		} else if len(peerNat.MappedPorts) > 0 {
			add(peerNat.MappedPorts[0])
		}
	case stratHardSym:
		rng := rand.New(rand.NewSource(time.Now().UnixNano() ^ int64(pi.tid)))
		for _, p := range shuffledPorts(rng, hardScanBatch) {
			add(p)
		}
		if pi.base > 0 {
			add(pi.base)
		}
	}
	var out []*net.UDPAddr
	for _, ip := range ips {
		for _, p := range ports {
			out = append(out, &net.UDPAddr{IP: append(net.IP(nil), ip...), Port: p})
			if len(out) >= maxTargets {
				return out
			}
		}
	}
	return out
}

func punchUDP(ctx context.Context, conns []*net.UDPConn, targets []*net.UDPAddr, localTID, peerTID uint64, strategy, localMapped string, onEvent func(Event)) (net.Conn, error) {
	stop := make(chan struct{})
	var stopOnce sync.Once
	stopAll := func() { stopOnce.Do(func() { close(stop) }) }
	defer stopAll()

	hits := make(chan udpHit, len(conns))
	var wg sync.WaitGroup
	for i, c := range conns {
		wg.Add(1)
		go func(i int, c *net.UDPConn) {
			defer wg.Done()
			buf := make([]byte, 1500)
			for {
				n, src, err := c.ReadFromUDP(buf)
				if err != nil {
					return
				}
				if src == nil {
					continue
				}
				kind, tid, err := decodePacket(buf[:n])
				if err != nil || !acceptedTID(tid, localTID, peerTID) {
					continue
				}
				if kind == packetSYN {
					_, _ = c.WriteToUDP(encodePacket(packetSACK, localTID), src)
					continue
				}
				select {
				case hits <- udpHit{index: i, tid: tid, remote: src}:
				case <-stop:
				}
				return
			}
		}(i, c)
	}

	go func() {
		interval := initialInterval
		batch := 8
		if len(targets) < batch {
			batch = len(targets)
		}
		cursor := 0
		for {
			select {
			case <-stop:
				return
			case <-ctx.Done():
				return
			default:
			}
			for _, c := range conns {
				for j := 0; j < batch; j++ {
					target := targets[(cursor+j)%len(targets)]
					_, _ = c.WriteToUDP(encodePacket(packetSYN, localTID), target)
				}
			}
			cursor = (cursor + batch) % len(targets)
			timer := time.NewTimer(interval)
			select {
			case <-stop:
				timer.Stop()
				return
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
			interval = nextInterval(interval)
		}
	}()

	select {
	case hit := <-hits:
		stopAll()
		winner := conns[hit.index]
		for i, c := range conns {
			if i != hit.index {
				_ = c.Close()
			}
		}
		wg.Wait()
		conn := &udpStreamConn{
			conn:   winner,
			remote: hit.remote,
			local:  winner.LocalAddr(),
			raddr:  hit.remote,
		}
		// 打洞成功后启动 STUN 保活，维持 NAT 映射（周期 30s）。
		conn.startKeepAlive(30 * time.Second)
		emitEvent(onEvent, Event{
			Protocol:    protocolUDP,
			Strategy:    strategy,
			TID:         localTID,
			LocalMapped: addrString(conn.LocalAddr()),
			Remote:      addrString(conn.RemoteAddr()),
			Success:     true,
		})
		return conn, nil
	case <-ctx.Done():
		stopAll()
		closeConns(conns)
		wg.Wait()
		emitEvent(onEvent, Event{
			Protocol:    protocolUDP,
			Strategy:    strategy,
			TID:         localTID,
			LocalMapped: localMapped,
			Success:     false,
			Detail:      "punch failed",
		})
		return nil, ctx.Err()
	}
}

type udpStreamConn struct {
	conn            *net.UDPConn
	remote          *net.UDPAddr
	local           net.Addr
	raddr           net.Addr
	closeOnce       sync.Once
	closeErr        error
	keepAliveCancel context.CancelFunc
}

// startKeepAlive 对该打洞链路做周期性 STUN 保活：只向 STUN 服务器发 Binding
// Request（不读响应，避免与数据 Read 循环竞争），维持 NAT 映射不过期。
// 映射变化的检测由上层周期性 detectNAT 负责。
func (c *udpStreamConn) startKeepAlive(interval time.Duration) {
	if interval <= 0 || c.conn == nil {
		return
	}
	addrs := nat.ResolveServers(stunServers())
	if len(addrs) == 0 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	c.keepAliveCancel = cancel
	packet := nat.BindingRequest()
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				for _, addr := range addrs {
					if _, err := c.conn.WriteToUDP(packet, addr); err != nil {
						return
					}
				}
			}
		}
	}()
}

func (c *udpStreamConn) Read(p []byte) (int, error) {
	for {
		n, src, err := c.conn.ReadFromUDP(p)
		if err != nil {
			return 0, err
		}
		if !sameUDPAddr(src, c.remote) {
			continue
		}
		return n, nil
	}
}

func (c *udpStreamConn) Write(p []byte) (int, error) {
	return c.conn.WriteToUDP(p, c.remote)
}

func (c *udpStreamConn) Close() error {
	c.closeOnce.Do(func() {
		if c.keepAliveCancel != nil {
			c.keepAliveCancel()
		}
		c.closeErr = c.conn.Close()
	})
	return c.closeErr
}

func (c *udpStreamConn) LocalAddr() net.Addr  { return c.local }
func (c *udpStreamConn) RemoteAddr() net.Addr { return c.raddr }

func (c *udpStreamConn) SetDeadline(t time.Time) error {
	return c.conn.SetDeadline(t)
}

func (c *udpStreamConn) SetReadDeadline(t time.Time) error {
	return c.conn.SetReadDeadline(t)
}

func (c *udpStreamConn) SetWriteDeadline(t time.Time) error {
	return c.conn.SetWriteDeadline(t)
}

func sameUDPAddr(a, b *net.UDPAddr) bool {
	if a == nil || b == nil {
		return false
	}
	return a.Port == b.Port && a.IP.Equal(b.IP)
}
