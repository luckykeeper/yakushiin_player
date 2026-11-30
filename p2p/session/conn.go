package session

import (
	"bufio"
	"io"
	"sync"
	"time"

	"noaHandler/p2p/framing"
)

// Connection 是 ICE 直连之上的带锁帧连接，供文件协议复用。
type Connection struct {
	reader     *bufio.Reader
	writer     io.Writer
	mu         sync.Mutex
	closeFn    func() error
	deadlineFn func(time.Time) error
}

// NewConnection 允许用任意 io.Reader/Writer 构造连接（便于测试）
func NewConnection(r io.Reader, w io.Writer, closeFn func() error) *Connection {
	return &Connection{reader: bufio.NewReader(r), writer: w, closeFn: closeFn}
}

// SetDeadline 设置底层连接读写期限（ICE 连接支持；测试用 net.Pipe 可不设置）
func (c *Connection) SetDeadline(t time.Time) error {
	if c.deadlineFn == nil {
		return nil
	}
	return c.deadlineFn(t)
}

// Send 发送一帧；写操作串行化，避免并发帧交错。
func (c *Connection) Send(header interface{}, payload []byte) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return framing.WriteFrame(c.writer, header, payload)
}

// Receive 读取一帧
func (c *Connection) Receive() (*framing.Frame, error) {
	return framing.ReadFrame(c.reader)
}

// Close 关闭底层连接
func (c *Connection) Close() error {
	if c.closeFn != nil {
		return c.closeFn()
	}
	return nil
}
