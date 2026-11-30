package nat

import (
	"context"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/huin/goupnp/dcps/internetgateway1"
	"github.com/huin/goupnp/dcps/internetgateway2"
	natpmp "github.com/jackpal/go-nat-pmp"
	"github.com/pion/stun/v4"
)

const (
	probeTimeout   = 3 * time.Second
	filterTimeout  = 600 * time.Millisecond
	pmpTimeout     = 300 * time.Millisecond
	upnpTimeout    = 2500 * time.Millisecond
	lease          = 30 * time.Minute
	maxPortSpan    = 15
	maxPortDelta   = 100
	maxSecondTries = 4
	mappingDesc    = "noa-p2p"
)

type MappedAddr struct {
	IP   net.IP
	Port int
}

type NATType string

const (
	Unknown          NATType = "Unknown"
	OpenInternet     NATType = "OpenInternet"
	NoPAT            NATType = "NoPAT"
	FullCone         NATType = "FullCone"
	Restricted       NATType = "Restricted"
	PortRestricted   NATType = "PortRestricted"
	SymmetricEasyInc NATType = "SymmetricEasyInc"
	SymmetricEasyDec NATType = "SymmetricEasyDec"
	Symmetric        NATType = "Symmetric"
	SymUdpFirewall   NATType = "SymUdpFirewall"
)

type Info struct {
	Type        NATType
	PublicIP    net.IP
	MappedPorts []int
}

type Mapping struct {
	Protocol     string
	InternalPort int
	ExternalPort int
	ExternalIP   net.IP
	Lifetime     time.Duration
}

type probeResult struct {
	ip   net.IP
	port int
	msg  *stun.Message
}

type upnpClient interface {
	GetExternalIPAddressCtx(ctx context.Context) (string, error)
	AddPortMappingCtx(ctx context.Context, remoteHost string, externalPort uint16, protocol string, internalPort uint16, internalClient string, enabled bool, description string, leaseDuration uint32) error
}

func Detect(ctx context.Context, servers []string) Info {
	info := Info{Type: Unknown}
	if ctx == nil || ctx.Err() != nil || len(servers) < 2 {
		return info
	}
	var cancel context.CancelFunc
	ctx, cancel = context.WithTimeout(ctx, 3*probeTimeout)
	defer cancel()
	addrs := resolveServers(servers)
	if len(addrs) < 2 {
		return info
	}
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero})
	if err != nil {
		return info
	}
	defer conn.Close()
	localPort := conn.LocalAddr().(*net.UDPAddr).Port

	var results []probeResult
	var used []*net.UDPAddr
	for _, addr := range addrs {
		if ctx.Err() != nil {
			return info
		}
		result, err := probe(ctx, conn, addr, nil, probeTimeout)
		if err != nil {
			continue
		}
		results = append(results, result)
		used = append(used, addr)
		if len(results) == 2 {
			break
		}
	}
	if len(results) < 2 {
		return info
	}
	first, second := results[0], results[1]

	info.PublicIP = append(net.IP(nil), first.ip...)
	info.MappedPorts = []int{first.port, second.port}
	if first.port != second.port {
		info.Type = classifySymmetric(ctx, used[0], localPort, first.port, second.port)
		return info
	}
	info.Type = classifyCone(ctx, conn, used[0], first, localPort)
	return info
}

// STUN 映射探测必须有界：串行遍历大量服务器且单次 3s 超时会耗尽打洞 ctx，
// 在无外网 UDP 的环境（CI/蜂窝网）下导致整个打洞流程超时。
const (
	mapSocketBudget       = 1500 * time.Millisecond
	mapSocketProbeTimeout = 600 * time.Millisecond
)

func MapSocket(ctx context.Context, conn *net.UDPConn, servers []string) MappedAddr {
	if conn == nil || ctx == nil || ctx.Err() != nil {
		return MappedAddr{}
	}
	probeCtx, cancel := context.WithTimeout(ctx, mapSocketBudget)
	defer cancel()
	for _, addr := range resolveServers(servers) {
		if probeCtx.Err() != nil {
			break
		}
		result, err := probe(probeCtx, conn, addr, nil, mapSocketProbeTimeout)
		if err == nil {
			return MappedAddr{IP: append(net.IP(nil), result.ip...), Port: result.port}
		}
	}
	return MappedAddr{}
}

func MapPorts(ctx context.Context, internalPort int) []Mapping {
	if ctx == nil || ctx.Err() != nil || internalPort < 1 || internalPort > 65535 {
		return nil
	}
	mappings := upnpMappings(ctx, internalPort)
	return append(mappings, pmpMappings(ctx, internalPort)...)
}

// Punchable 报告该 NAT 类型理论上是否可打洞。
// 参照 Syncthing 的 isCurrentNATTypePunchable 思路独立实现：
// 硬对称（端口随机跳跃）理论不可打洞，其余类型均有打洞可能。
// EasySym（递增/递减）单向可打洞，双端都 EasySym 时端口预测成功率较高。
func Punchable(t NATType) bool {
	switch t {
	case OpenInternet, NoPAT, FullCone, Restricted, PortRestricted,
		SymmetricEasyInc, SymmetricEasyDec, SymUdpFirewall:
		return true
	default:
		return false
	}
}

// PunchPair 判断两端 NAT 组合理论上是否值得尝试 UDP 打洞。
// 任一端不可打洞即跳过；两端都是硬对称（随机端口）时也跳过。
func PunchPair(local, peer NATType) bool {
	if !Punchable(local) || !Punchable(peer) {
		return false
	}
	// 两端都是硬对称：端口随机跳跃，理论不可能，避免无效尝试。
	if local == Symmetric && peer == Symmetric {
		return false
	}
	return true
}

func Classify(info Info) string {
	switch info.Type {
	case OpenInternet:
		return "open"
	case NoPAT:
		return "nopat"
	case FullCone:
		return "full-cone"
	case Restricted:
		return "restricted"
	case PortRestricted:
		return "port-restricted"
	case SymmetricEasyInc:
		return "easy-inc"
	case SymmetricEasyDec:
		return "easy-dec"
	case Symmetric:
		return "symmetric"
	case SymUdpFirewall:
		return "sym-udp-firewall"
	default:
		return "unknown"
	}
}

// BindingRequest 返回一个 STUN Binding Request 的原始数据，
// 供打洞链路周期性保活使用（只发不读，维持 NAT 映射）。
func BindingRequest() []byte {
	req := stun.MustBuild(stun.BindingRequest, stun.TransactionID)
	return req.Raw
}

// ResolveServers 解析 STUN 服务器地址为 UDPAddr（导出供保活使用）。
func ResolveServers(servers []string) []*net.UDPAddr {
	return resolveServers(servers)
}

func resolveServers(servers []string) []*net.UDPAddr {
	var addrs []*net.UDPAddr
	seen := make(map[string]bool)
	for _, raw := range servers {
		s := strings.TrimSpace(raw)
		if i := strings.Index(s, "://"); i >= 0 {
			s = s[i+3:]
		} else {
			s = strings.TrimPrefix(strings.TrimPrefix(s, "stuns:"), "stun:")
		}
		if s == "" {
			continue
		}
		if _, _, err := net.SplitHostPort(s); err != nil {
			s = net.JoinHostPort(s, strconv.Itoa(stun.DefaultPort))
		}
		addr, err := net.ResolveUDPAddr("udp4", s)
		if err != nil || seen[addr.String()] {
			continue
		}
		seen[addr.String()] = true
		addrs = append(addrs, addr)
	}
	return addrs
}

func probe(ctx context.Context, conn *net.UDPConn, addr *net.UDPAddr, extra stun.Setter, timeout time.Duration) (probeResult, error) {
	var res probeResult
	if err := ctx.Err(); err != nil {
		return res, err
	}
	req := stun.MustBuild(stun.BindingRequest, stun.TransactionID)
	if extra != nil {
		if err := extra.AddTo(req); err != nil {
			return res, err
		}
	}
	deadline := time.Now().Add(timeout)
	if ctxDeadline, ok := ctx.Deadline(); ok && ctxDeadline.Before(deadline) {
		deadline = ctxDeadline
	}
	if err := conn.SetDeadline(deadline); err != nil {
		return res, err
	}
	defer conn.SetDeadline(time.Time{})
	if _, err := conn.WriteToUDP(req.Raw, addr); err != nil {
		return res, err
	}
	buf := make([]byte, 1500)
	for {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		n, src, err := conn.ReadFromUDP(buf)
		if err != nil {
			return res, err
		}
		if src == nil || !src.IP.Equal(addr.IP) {
			continue
		}
		msg := &stun.Message{Raw: buf[:n]}
		if err := msg.Decode(); err != nil {
			continue
		}
		if msg.Type != stun.BindingSuccess || msg.TransactionID != req.TransactionID {
			continue
		}
		var xor stun.XORMappedAddress
		if err := xor.GetFrom(msg); err == nil && xor.IP != nil && xor.Port > 0 {
			res.ip = append(net.IP(nil), xor.IP.To4()...)
			res.port = xor.Port
			res.msg = msg
			return res, nil
		}
		var mapped stun.MappedAddress
		if err := mapped.GetFrom(msg); err == nil && mapped.IP != nil && mapped.Port > 0 {
			res.ip = append(net.IP(nil), mapped.IP.To4()...)
			res.port = mapped.Port
			res.msg = msg
			return res, nil
		}
	}
}

func classifyCone(ctx context.Context, conn *net.UDPConn, addr *net.UDPAddr, first probeResult, localPort int) NATType {
	if isLocalIP(first.ip) {
		return NoPAT
	}
	if isPublicIP(first.ip) && first.port == localPort {
		return OpenInternet
	}
	if first.msg != nil {
		if _, err := first.msg.Get(stun.AttrOtherAddress); err == nil {
			changeIPAndPort := stun.RawAttribute{Type: stun.AttrChangeRequest, Value: []byte{0x06, 0x00, 0x00, 0x00}}
			if _, err := probe(ctx, conn, addr, changeIPAndPort, filterTimeout); err == nil {
				return FullCone
			}
			changePortOnly := stun.RawAttribute{Type: stun.AttrChangeRequest, Value: []byte{0x02, 0x00, 0x00, 0x00}}
			if _, err := probe(ctx, conn, addr, changePortOnly, filterTimeout); err == nil {
				return Restricted
			}
			return PortRestricted
		}
	}
	return FullCone
}

func classifySymmetric(ctx context.Context, addr *net.UDPAddr, localPort, firstPort, secondPort int) NATType {
	span := abs(secondPort - firstPort)
	if span == 0 || span > maxPortSpan {
		return Symmetric
	}
	nextPort, err := probeSecondPort(ctx, addr, localPort)
	if err != nil {
		return Symmetric
	}
	diff := nextPort - firstPort
	if diff > 0 && diff < maxPortDelta {
		return SymmetricEasyInc
	}
	if diff < 0 && -diff < maxPortDelta {
		return SymmetricEasyDec
	}
	return Symmetric
}

func probeSecondPort(ctx context.Context, addr *net.UDPAddr, localPort int) (int, error) {
	var conn *net.UDPConn
	var err error
	for i := 1; i <= maxSecondTries; i++ {
		conn, err = net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: localPort + i})
		if err == nil {
			break
		}
	}
	if conn == nil {
		conn, err = net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero})
		if err != nil {
			return 0, err
		}
	}
	defer conn.Close()
	res, err := probe(ctx, conn, addr, nil, probeTimeout)
	if err != nil {
		return 0, err
	}
	return res.port, nil
}

func upnpMappings(ctx context.Context, internalPort int) []Mapping {
	discoveryCtx, cancel := context.WithTimeout(ctx, upnpTimeout)
	defer cancel()
	var clients []upnpClient
	if list, _, err := internetgateway1.NewWANIPConnection1ClientsCtx(discoveryCtx); err == nil {
		for _, c := range list {
			clients = append(clients, c)
		}
	}
	if list, _, err := internetgateway1.NewWANPPPConnection1ClientsCtx(discoveryCtx); err == nil {
		for _, c := range list {
			clients = append(clients, c)
		}
	}
	if list, _, err := internetgateway2.NewWANIPConnection2ClientsCtx(discoveryCtx); err == nil {
		for _, c := range list {
			clients = append(clients, c)
		}
	}
	var mappings []Mapping
	internalIP := internalIPv4().String()
	for _, c := range clients {
		if discoveryCtx.Err() != nil {
			break
		}
		external, err := c.GetExternalIPAddressCtx(discoveryCtx)
		if err != nil {
			continue
		}
		ip := net.ParseIP(strings.TrimSpace(external))
		if ip == nil {
			continue
		}
		for _, protocol := range []string{"TCP", "UDP"} {
			if discoveryCtx.Err() != nil {
				break
			}
			err := c.AddPortMappingCtx(discoveryCtx, "", uint16(internalPort), protocol, uint16(internalPort), internalIP, true, mappingDesc, uint32(lease/time.Second))
			if err != nil {
				continue
			}
			mappings = append(mappings, Mapping{
				Protocol:     protocol,
				InternalPort: internalPort,
				ExternalPort: internalPort,
				ExternalIP:   ip,
				Lifetime:     lease,
			})
		}
	}
	return mappings
}

func pmpMappings(ctx context.Context, internalPort int) []Mapping {
	var mappings []Mapping
	for _, gateway := range gatewayCandidates() {
		if ctx.Err() != nil {
			break
		}
		client := natpmp.NewClientWithTimeout(gateway, pmpTimeout)
		external, err := client.GetExternalAddress()
		if err != nil {
			continue
		}
		ip := net.IPv4(external.ExternalIPAddress[0], external.ExternalIPAddress[1], external.ExternalIPAddress[2], external.ExternalIPAddress[3])
		for _, protocol := range []string{"tcp", "udp"} {
			if ctx.Err() != nil {
				break
			}
			result, err := client.AddPortMapping(protocol, internalPort, internalPort, int(lease/time.Second))
			if err != nil {
				continue
			}
			mappings = append(mappings, Mapping{
				Protocol:     strings.ToUpper(protocol),
				InternalPort: internalPort,
				ExternalPort: int(result.MappedExternalPort),
				ExternalIP:   ip,
				Lifetime:     time.Duration(result.PortMappingLifetimeInSeconds) * time.Second,
			})
		}
		break
	}
	return mappings
}

func gatewayCandidates() []net.IP {
	var out []net.IP
	seen := make(map[string]bool)
	add := func(ip net.IP) {
		if ip == nil || ip.To4() == nil || ip.IsUnspecified() || seen[ip.String()] {
			return
		}
		seen[ip.String()] = true
		out = append(out, ip.To4())
	}
	if raw, err := os.ReadFile("/proc/net/route"); err == nil {
		for _, line := range strings.Split(string(raw), "\n") {
			fields := strings.Fields(line)
			if len(fields) < 3 || fields[1] != "00000000" {
				continue
			}
			value, err := strconv.ParseUint(fields[2], 16, 32)
			if err != nil || value == 0 {
				continue
			}
			add(net.IPv4(byte(value), byte(value>>8), byte(value>>16), byte(value>>24)))
		}
	}
	if local := internalIPv4(); local != nil {
		add(net.IPv4(local[0], local[1], local[2], 1))
		add(net.IPv4(local[0], local[1], local[2], 254))
		add(net.IPv4(local[0], local[1], 0, 1))
	}
	return out
}

func internalIPv4() net.IP {
	conn, err := net.Dial("udp4", "198.51.100.1:9")
	if err == nil {
		defer conn.Close()
		if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok {
			if ip := addr.IP.To4(); ip != nil {
				return ip
			}
		}
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		return net.IPv4(127, 0, 0, 1)
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP.To4()
			case *net.IPAddr:
				ip = v.IP.To4()
			}
			if ip != nil && !ip.IsLoopback() {
				return ip
			}
		}
	}
	return net.IPv4(127, 0, 0, 1)
}

func isLocalIP(ip net.IP) bool {
	if ip == nil || ip.To4() == nil {
		return false
	}
	ifaces, err := net.Interfaces()
	if err != nil {
		return false
	}
	for _, iface := range ifaces {
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			var local net.IP
			switch v := a.(type) {
			case *net.IPNet:
				local = v.IP.To4()
			case *net.IPAddr:
				local = v.IP.To4()
			}
			if local != nil && local.Equal(ip) {
				return true
			}
		}
	}
	return false
}

func isPublicIP(ip net.IP) bool {
	if ip == nil || ip.To4() == nil {
		return false
	}
	return !ip.IsPrivate() && !ip.IsLoopback() && !ip.IsLinkLocalUnicast() && !ip.IsLinkLocalMulticast() && !ip.IsUnspecified()
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
