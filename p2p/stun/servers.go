package stun

// Servers 返回内置公共 STUN 服务器 URL（Pion ICE 格式）。
// 列表来自公开资料整理，按“国内优先 + 国际大厂兜底”排序；运行时若某个不可达，ICE 会自动继续尝试其他服务器。
func Servers() []string {
	return []string{
		// 国内：视频/路由器/直播平台公开 STUN
		"stun:stun.miwifi.com:3478",
		"stun:stun.chat.bilibili.com:3478",
		"stun:stun.qqlive.qq.com:3478",
		"stun:stun.douyucdn.cn:18000",
		"stun:stun.hitv.com:3478",
		"stun:stun.cdnbye.com:3478",
		"stun:stun.yy.com:3478",
		"stun:stun.gl.ugreen.cloud:3478",
		"stun:stun.hot-chilli.net:3478",

		// 国际：大厂/公开免费服务
		"stun:stun.cloudflare.com:3478",
		"stun:stun.l.google.com:19302",
		"stun:stun1.l.google.com:19302",
		"stun:stun2.l.google.com:19302",
		"stun:stun3.l.google.com:19302",
		"stun:stun4.l.google.com:19302",
		"stun:global.stun.twilio.com:3478",
		"stun:stun.nextcloud.com:3478",
		"stun:stun.nextcloud.com:443",
		"stun:stun.telnyx.com:3478",
		"stun:stun.linphone.org:3478",
		"stun:stun.framasoft.org:3478",
		"stun:stun.relay.metered.ca:80",
	}
}
