package mobile

import (
	"encoding/json"

	"noaHandler/p2p/core"
)

// Core 是 gomobile 暴露给 Flutter 的 API（移动端）
type Core struct {
	manager *core.Manager
}

// NewCore 创建实例
func NewCore() *Core {
	return &Core{manager: core.NewManager()}
}

// Start 连接 WSS 中继
func (c *Core) Start(token, apiURL, deviceID, deviceName, musicDir string) error {
	return c.manager.Start(token, apiURL, deviceID, deviceName, musicDir)
}

// SetAllowedMD5sJSON 设置本机可提供的文件 MD5 列表（gomobile 不支持 []string，统一传 JSON 字符串）
func (c *Core) SetAllowedMD5sJSON(md5JSON string) error {
	var md5s []string
	if err := json.Unmarshal([]byte(md5JSON), &md5s); err != nil {
		return err
	}
	c.manager.SetAllowedMD5s(md5s)
	return nil
}

// RequestFile 从直连/打洞设备取文件，失败时调用方需回落网关
func (c *Core) RequestFile(fileMD5, destDir string) (string, error) {
	return c.manager.RequestFile(fileMD5, destDir)
}

// StatusJSON 返回组网状态 JSON
func (c *Core) StatusJSON() string {
	return c.manager.StatusJSON()
}

// Stop 停止组网
func (c *Core) Stop() error {
	return c.manager.Stop()
}
