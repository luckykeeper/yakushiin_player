package holepunch

import "testing"

// 打洞单元测试走 loopback，无需真实 STUN 映射。
// 注入空列表避免 MapSocket 在无外网 UDP 环境耗尽打洞 ctx（CI 偶发超时）。
func TestMain(m *testing.M) {
	stunServers = func() []string { return nil }
	m.Run()
}
