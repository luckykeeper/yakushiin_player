package holepunch

import (
	"encoding/json"
	"net"
	"strconv"
)

const (
	protocolUDP = "udp"
	protocolTCP = "tcp"

	strategyConeToConeString       = "cone_to_cone"
	strategySymToConeString        = "sym_to_cone"
	strategyEasySymToEasySymString = "easy_sym_to_easy_sym"
	strategyHardSymString          = "hard_sym"
	strategyConeToSymString        = "cone_to_sym"
	strategyTCPSamePortString      = "tcp_same_port"
)

type Event struct {
	Protocol    string
	Strategy    string
	TID         uint64
	LocalMapped string
	Remote      string
	Success     bool
	Detail      string
}

// eventJSON 将 TID 输出为十进制字符串：uint64 大于 2^63-1 时 JSON 数字
// 在 Dart 侧会先变成 double 再被截断为 int64 最大值，导致日志里出现
// 大量 tid=9223372036854775807，无法区分不同打洞会话。
type eventJSON struct {
	Protocol    string `json:"Protocol"`
	Strategy    string `json:"Strategy"`
	TID         string `json:"TID"`
	LocalMapped string `json:"LocalMapped"`
	Remote      string `json:"Remote"`
	Success     bool   `json:"Success"`
	Detail      string `json:"Detail"`
}

func (e Event) MarshalJSON() ([]byte, error) {
	return json.Marshal(eventJSON{
		Protocol:    e.Protocol,
		Strategy:    e.Strategy,
		TID:         strconv.FormatUint(e.TID, 10),
		LocalMapped: e.LocalMapped,
		Remote:      e.Remote,
		Success:     e.Success,
		Detail:      e.Detail,
	})
}

func (s udpStrategy) String() string {
	switch s {
	case stratConeToCone:
		return strategyConeToConeString
	case stratSymToCone:
		return strategySymToConeString
	case stratEasySymToEasySym:
		return strategyEasySymToEasySymString
	case stratHardSym:
		return strategyHardSymString
	case stratConeToSym:
		return strategyConeToSymString
	}
	return ""
}

func emitEvent(onEvent func(Event), ev Event) {
	if onEvent != nil {
		onEvent(ev)
	}
}

func addrString(a net.Addr) string {
	if a == nil {
		return ""
	}
	return a.String()
}
