package discovery

import (
	"context"
	"fmt"
	"net"
	"net/url"
	"strings"
	"sync"
	"time"

	"noaHandler/p2p/transport"
)

const (
	BroadcastPort   = 21028
	BroadcastPeriod = 30 * time.Second
	ProtocolVersion = 2
	multicastGroup  = "ff12::8384"
)

type Manager struct {
	self     Announce
	onPeer   func(Announce)
	mu       sync.RWMutex
	peers    map[string]Announce
	stopCh   chan struct{}
	ipv4Conn *net.UDPConn
	ipv6Conn []*net.UDPConn
}

func Start(self Announce, onPeer func(Announce)) (*Manager, error) {
	m := &Manager{
		self:   self,
		onPeer: onPeer,
		peers:  make(map[string]Announce),
		stopCh: make(chan struct{}),
	}
	lc := net.ListenConfig{Control: transport.ReuseControl}
	conn4, err := lc.ListenPacket(context.Background(), "udp4", fmt.Sprintf(":%d", BroadcastPort))
	if err == nil {
		m.ipv4Conn = conn4.(*net.UDPConn)
		go m.readLoop(m.ipv4Conn)
	}
	group := net.ParseIP(multicastGroup).To16()
	if group != nil {
		ifaces, err := transport.Interfaces()
		if err == nil {
			for i := range ifaces {
				iface := ifaces[i]
				if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
					continue
				}
				conn, err := net.ListenMulticastUDP("udp6", &iface, &net.UDPAddr{IP: group, Port: BroadcastPort})
				if err != nil {
					continue
				}
				m.ipv6Conn = append(m.ipv6Conn, conn)
				go m.readLoop(conn)
			}
		}
	}
	go m.run()
	return m, nil
}

func (m *Manager) Stop() {
	close(m.stopCh)
	if m.ipv4Conn != nil {
		_ = m.ipv4Conn.Close()
	}
	for _, conn := range m.ipv6Conn {
		_ = conn.Close()
	}
}

func (m *Manager) run() {
	m.announce()
	ticker := time.NewTicker(BroadcastPeriod)
	defer ticker.Stop()
	for {
		select {
		case <-m.stopCh:
			return
		case <-ticker.C:
			m.announce()
		}
	}
}

func (m *Manager) announce() {
	frame := Enframe(m.self)
	if m.ipv4Conn != nil {
		targets := []net.IP{net.IPv4(255, 255, 255, 255)}
		ifaces, err := transport.Interfaces()
		if err == nil {
			for _, iface := range ifaces {
				if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 || transport.IsPointToPoint(iface) {
					continue
				}
				addrs, err := iface.Addrs()
				if err != nil {
					continue
				}
				for _, addr := range addrs {
					ipNet, ok := addr.(*net.IPNet)
					if !ok || ipNet.IP.To4() == nil || len(ipNet.Mask) != net.IPv4len {
						continue
					}
					targets = append(targets, ipv4Broadcast(ipNet.IP, ipNet.Mask))
				}
			}
		}
		for _, ip := range targets {
			_, _ = m.ipv4Conn.WriteToUDP(frame, &net.UDPAddr{IP: ip, Port: BroadcastPort})
		}
	}
	if len(m.ipv6Conn) > 0 {
		_, _ = m.ipv6Conn[0].WriteToUDP(frame, &net.UDPAddr{IP: net.ParseIP(multicastGroup), Port: BroadcastPort})
	}
}

func (m *Manager) readLoop(conn *net.UDPConn) {
	buf := make([]byte, 65535)
	for {
		n, remote, err := conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		select {
		case <-m.stopCh:
			return
		default:
		}
		announce, err := Deframe(buf[:n])
		if err != nil || announce.DeviceID == m.self.DeviceID || announce.DeviceID == "" {
			continue
		}
		announce.Addresses = fillAddresses(announce.Addresses, remote.IP)
		key := fmt.Sprintf("%s/%d", announce.DeviceID, announce.InstanceID)
		m.mu.Lock()
		old, exists := m.peers[key]
		m.peers[key] = announce
		m.mu.Unlock()
		if !exists || !sameAddresses(old.Addresses, announce.Addresses) {
			if m.onPeer != nil {
				m.onPeer(announce)
			}
			m.announce()
		}
	}
}

func fillAddresses(addresses []string, source net.IP) []string {
	result := make([]string, 0, len(addresses))
	for _, raw := range addresses {
		addr, err := url.Parse(raw)
		if err != nil {
			continue
		}
		host, port, err := net.SplitHostPort(addr.Host)
		if err != nil {
			continue
		}
		if host == "" || net.ParseIP(host).IsUnspecified() {
			addr.Host = net.JoinHostPort(source.String(), port)
		}
		result = append(result, addr.String())
	}
	return result
}

func sameAddresses(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if strings.TrimSpace(a[i]) != strings.TrimSpace(b[i]) {
			return false
		}
	}
	return true
}

func ipv4Broadcast(ip net.IP, mask net.IPMask) net.IP {
	result := make(net.IP, net.IPv4len)
	for i := 0; i < net.IPv4len; i++ {
		result[i] = ip.To4()[i] | ^mask[i]
	}
	return result
}
