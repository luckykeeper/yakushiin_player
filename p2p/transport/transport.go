package transport

import (
	"context"
	"fmt"
	"math/rand"
	"net"
	"syscall"
	"time"
)

type Kind string

const (
	KindTCPLAN  Kind = "tcp_lan"
	KindTCPWAN  Kind = "tcp_wan"
	KindQUICLAN Kind = "quic_lan"
	KindQUICWAN Kind = "quic_wan"
	KindRelay   Kind = "wss_relay"
)

type Conn struct {
	net.Conn
	kind Kind
}

func Wrap(c net.Conn, kind Kind) *Conn {
	return &Conn{Conn: c, kind: kind}
}

func (c *Conn) Kind() Kind {
	return c.kind
}

func Interfaces() ([]net.Interface, error) {
	return systemInterfaces()
}

func ReuseControl(network, address string, c syscall.RawConn) error {
	return reuseControl(network, address, c)
}

func IsPointToPoint(iface net.Interface) bool {
	return iface.Flags&net.FlagPointToPoint != 0
}

func LocalIPs() []net.IP {
	ifaces, err := systemInterfaces()
	if err != nil {
		return nil
	}
	result := make([]net.IP, 0)
	seen := make(map[string]bool)
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, item := range addrs {
			var ip net.IP
			switch value := item.(type) {
			case *net.IPNet:
				ip = value.IP
			case *net.IPAddr:
				ip = value.IP
			}
			if ip == nil || ip.IsUnspecified() || ip.IsMulticast() || ip.IsLinkLocalUnicast() {
				continue
			}
			key := ip.String()
			if seen[key] {
				continue
			}
			seen[key] = true
			result = append(result, ip)
		}
	}
	if len(result) == 0 {
		if conn, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv4(223, 5, 5, 5), Port: 53}); err == nil {
			if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok && addr.IP != nil && !addr.IP.IsUnspecified() {
				result = append(result, addr.IP)
			}
			_ = conn.Close()
		}
	}
	return result
}

func FindPort() int {
	for port := 22000; port <= 22100; port++ {
		tcp, err := net.Listen("tcp", fmt.Sprintf("0.0.0.0:%d", port))
		if err != nil {
			continue
		}
		_ = tcp.Close()
		udp, err := net.ListenPacket("udp", fmt.Sprintf("0.0.0.0:%d", port))
		if err != nil {
			continue
		}
		_ = udp.Close()
		return port
	}
	for i := 0; i < 256; i++ {
		port := 49152 + rand.Intn(16384)
		tcp, err := net.Listen("tcp", fmt.Sprintf("0.0.0.0:%d", port))
		if err != nil {
			continue
		}
		_ = tcp.Close()
		udp, err := net.ListenPacket("udp", fmt.Sprintf("0.0.0.0:%d", port))
		if err != nil {
			continue
		}
		_ = udp.Close()
		return port
	}
	return 0
}

func ListenTCP(port int) (net.Listener, error) {
	lc := net.ListenConfig{Control: reuseControl}
	return lc.Listen(context.Background(), "tcp", fmt.Sprintf("0.0.0.0:%d", port))
}

func DialTCP(ctx context.Context, address string, localPort int) (net.Conn, error) {
	d := net.Dialer{
		Timeout: 10 * time.Second,
		Control: reuseControl,
	}
	if localPort > 0 {
		d.LocalAddr = &net.TCPAddr{IP: net.IPv4zero, Port: localPort}
	}
	return d.DialContext(ctx, "tcp", address)
}
