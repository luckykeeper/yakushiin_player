package holepunch

import (
	"context"
	"errors"
	"net"

	"noaHandler/p2p/nat"
)

type Endpoint struct {
	IP   net.IP
	Port int
}

type PeerEndpoints struct {
	UDP []Endpoint
	TCP []Endpoint
	Nat nat.Info
}

const (
	KeyAction = "action"
	KeyTID    = "tid"
	KeyIP     = "ip"
	KeyNAT    = "nat"
	KeyUDP    = "udp"
	KeyTCP    = "tcp"
	KeyBase   = "base"
	KeyArray  = "array"
	KeyPort   = "port"

	ActionHello = "hello"
	ActionStart = "start"
)

type udpStrategy int

const (
	stratConeToCone udpStrategy = iota
	stratSymToCone
	stratEasySymToEasySym
	stratHardSym
	stratConeToSym
)

func UDP(ctx context.Context, localPort int, localNat nat.Info, peer PeerEndpoints, exchange func(context.Context, map[string]any) (map[string]any, error)) (net.Conn, error) {
	return UDPWithEvent(ctx, localPort, localNat, peer, exchange, nil)
}

func UDPWithEvent(ctx context.Context, localPort int, localNat nat.Info, peer PeerEndpoints, exchange func(context.Context, map[string]any) (map[string]any, error), onEvent func(Event)) (net.Conn, error) {
	return udpPunch(ctx, localPort, localNat, peer, exchange, onEvent)
}

func TCP(ctx context.Context, localPort int, localNat nat.Info, peer PeerEndpoints, exchange func(context.Context, map[string]any) (map[string]any, error)) (net.Conn, error) {
	return TCPWithEvent(ctx, localPort, localNat, peer, exchange, nil)
}

func TCPWithEvent(ctx context.Context, localPort int, localNat nat.Info, peer PeerEndpoints, exchange func(context.Context, map[string]any) (map[string]any, error), onEvent func(Event)) (net.Conn, error) {
	return tcpPunch(ctx, localPort, localNat, peer, exchange, onEvent)
}

func isSymmetric(t nat.NATType) bool {
	switch t {
	case nat.SymmetricEasyInc, nat.SymmetricEasyDec, nat.Symmetric, nat.SymUdpFirewall:
		return true
	}
	return false
}

func isEasySym(t nat.NATType) bool {
	return t == nat.SymmetricEasyInc || t == nat.SymmetricEasyDec
}

func chooseStrategy(local, peer nat.NATType) udpStrategy {
	localSym := isSymmetric(local)
	peerSym := isSymmetric(peer)
	switch {
	case !localSym && !peerSym:
		return stratConeToCone
	case localSym && !peerSym:
		return stratSymToCone
	case localSym && peerSym && isEasySym(local) && isEasySym(peer):
		return stratEasySymToEasySym
	case localSym && peerSym:
		return stratHardSym
	default:
		return stratConeToSym
	}
}

func publicIP(info nat.Info) net.IP {
	if info.PublicIP == nil {
		return nil
	}
	if v4 := info.PublicIP.To4(); v4 != nil {
		return append(net.IP(nil), v4...)
	}
	return append(net.IP(nil), info.PublicIP...)
}

func localEndpoints(info nat.Info, localPort int) []Endpoint {
	var out []Endpoint
	ip := publicIP(info)
	if ip != nil {
		for _, p := range info.MappedPorts {
			if p > 0 && p <= 65535 {
				out = append(out, Endpoint{IP: append(net.IP(nil), ip...), Port: p})
			}
		}
	}
	if len(out) == 0 && localPort > 0 && localPort <= 65535 {
		out = append(out, Endpoint{IP: net.IPv4zero, Port: localPort})
	}
	return out
}

var errNilExchange = errors.New("holepunch: nil exchange")
