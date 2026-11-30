package holepunch

import (
	"encoding/json"
	"net"
	"strconv"
	"strings"

	"noaHandler/p2p/nat"
)

type peerInfo struct {
	tid      uint64
	ip       net.IP
	natClass string
	udp      []Endpoint
	tcp      []Endpoint
	base     int
	array    []int
}

func endpointString(e Endpoint) string {
	ip := e.IP
	if ip == nil {
		ip = net.IPv4zero
	}
	return net.JoinHostPort(ip.String(), strconv.Itoa(e.Port))
}

func endpointStrings(list []Endpoint) []string {
	out := make([]string, 0, len(list))
	for _, e := range list {
		out = append(out, endpointString(e))
	}
	return out
}

func parseEndpointString(s string) (Endpoint, bool) {
	host, rawPort, err := net.SplitHostPort(strings.TrimSpace(s))
	if err != nil {
		return Endpoint{}, false
	}
	port, err := strconv.Atoi(rawPort)
	if err != nil || port < 1 || port > 65535 {
		return Endpoint{}, false
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return Endpoint{}, false
	}
	return Endpoint{IP: ip, Port: port}, true
}

func parseEndpointValues(v any) []Endpoint {
	switch list := v.(type) {
	case []Endpoint:
		return append([]Endpoint(nil), list...)
	case []string:
		var out []Endpoint
		for _, s := range list {
			if e, ok := parseEndpointString(s); ok {
				out = append(out, e)
			}
		}
		return out
	case []any:
		var out []Endpoint
		for _, item := range list {
			if s, ok := item.(string); ok {
				if e, ok := parseEndpointString(s); ok {
					out = append(out, e)
				}
				continue
			}
			if fields, ok := item.(map[string]any); ok {
				host, _ := asString(fields["ip"])
				port, _ := asInt(fields["port"])
				if ip := net.ParseIP(host); ip != nil && port > 0 && port <= 65535 {
					out = append(out, Endpoint{IP: ip, Port: port})
				}
			}
		}
		return out
	}
	return nil
}

func asString(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case []byte:
		return string(x), true
	}
	return "", false
}

func asInt(v any) (int, bool) {
	switch x := v.(type) {
	case int:
		return x, true
	case int32:
		return int(x), true
	case int64:
		return int(x), true
	case uint:
		return int(x), true
	case uint32:
		return int(x), true
	case uint64:
		return int(x), true
	case float64:
		return int(x), true
	case json.Number:
		if n, err := x.Int64(); err == nil {
			return int(n), true
		}
		if f, err := x.Float64(); err == nil {
			return int(f), true
		}
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(x)); err == nil {
			return n, true
		}
	}
	return 0, false
}

func asUint64(v any) (uint64, bool) {
	switch x := v.(type) {
	case uint64:
		return x, true
	case int64:
		if x >= 0 {
			return uint64(x), true
		}
	case int:
		if x >= 0 {
			return uint64(x), true
		}
	case float64:
		if x >= 0 {
			return uint64(x), true
		}
	case json.Number:
		if n, err := x.Int64(); err == nil && n >= 0 {
			return uint64(n), true
		}
	case string:
		if n, err := strconv.ParseUint(strings.TrimSpace(x), 10, 64); err == nil {
			return n, true
		}
	}
	return 0, false
}

func parseIntValues(v any) []int {
	switch list := v.(type) {
	case []int:
		return append([]int(nil), list...)
	case []any:
		var out []int
		for _, item := range list {
			if n, ok := asInt(item); ok {
				out = append(out, n)
			}
		}
		return out
	}
	return nil
}

func parsePeerInfo(resp map[string]any) peerInfo {
	var pi peerInfo
	if resp == nil {
		return pi
	}
	pi.tid, _ = asUint64(resp[KeyTID])
	if s, ok := asString(resp[KeyIP]); ok {
		pi.ip = net.ParseIP(s)
	}
	pi.natClass, _ = asString(resp[KeyNAT])
	pi.udp = parseEndpointValues(resp[KeyUDP])
	pi.tcp = parseEndpointValues(resp[KeyTCP])
	pi.base, _ = asInt(resp[KeyBase])
	pi.array = parseIntValues(resp[KeyArray])
	return pi
}

func helloRequest(tid uint64, info nat.Info, udp, tcp []Endpoint, base int, array []int) map[string]any {
	req := map[string]any{
		KeyAction: ActionHello,
		KeyTID:    tid,
		KeyNAT:    nat.Classify(info),
		KeyUDP:    endpointStrings(udp),
		KeyTCP:    endpointStrings(tcp),
		KeyBase:   base,
		KeyArray:  append([]int(nil), array...),
	}
	if ip := publicIP(info); ip != nil {
		req[KeyIP] = ip.String()
	}
	return req
}

// HelloResponse 构造打洞握手响应：TID 沿用对端 hello 的 TID（对端用它接受
// 后续 SYN/SACK），但携带的是本地 endpoint。这样即使本地此刻没有正在进行的
// 打洞请求，对端也能拿到正确的打洞目标，而不是把对端自己的地址回显回去。
func HelloResponse(req map[string]any, info nat.Info, localPort int) map[string]any {
	tid, _ := asUint64(req[KeyTID])
	return helloRequest(tid, info, localEndpoints(info, localPort), nil, localPort, nil)
}
