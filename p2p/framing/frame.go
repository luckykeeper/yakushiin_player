package framing

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
)

// MaxFrameSize 限制单帧总字节数，避免异常对端导致内存暴涨
const MaxFrameSize = 32 * 1024 * 1024

// Frame 是 ICE 连接上的基础传输单元：4 字节头长度 + 4 字节负载长度 + JSON 头 + 二进制负载
type Frame struct {
	Header  json.RawMessage
	Payload []byte
}

// WriteFrame 写入一帧
func WriteFrame(w io.Writer, header interface{}, payload []byte) error {
	headerBytes, err := json.Marshal(header)
	if err != nil {
		return err
	}
	if len(headerBytes) == 0 || len(headerBytes)+len(payload) > MaxFrameSize {
		return fmt.Errorf("frame too large: header=%d payload=%d", len(headerBytes), len(payload))
	}
	buf := make([]byte, 8, 8+len(headerBytes)+len(payload))
	binary.BigEndian.PutUint32(buf[0:4], uint32(len(headerBytes)))
	binary.BigEndian.PutUint32(buf[4:8], uint32(len(payload)))
	buf = append(buf, headerBytes...)
	buf = append(buf, payload...)
	_, err = w.Write(buf)
	return err
}

// ReadFrame 读取一帧（使用 bufio.Reader 可复用连接）
func ReadFrame(r *bufio.Reader) (*Frame, error) {
	lengths := make([]byte, 8)
	if _, err := io.ReadFull(r, lengths); err != nil {
		return nil, err
	}
	headerLen := binary.BigEndian.Uint32(lengths[0:4])
	payloadLen := binary.BigEndian.Uint32(lengths[4:8])
	if int64(headerLen)+int64(payloadLen) > MaxFrameSize {
		return nil, fmt.Errorf("frame too large: header=%d payload=%d", headerLen, payloadLen)
	}
	header := make([]byte, headerLen)
	if _, err := io.ReadFull(r, header); err != nil {
		return nil, err
	}
	payload := make([]byte, payloadLen)
	if _, err := io.ReadFull(r, payload); err != nil {
		return nil, err
	}
	return &Frame{Header: header, Payload: payload}, nil
}

// DecodeHeader 将帧头反序列化为具体消息
func DecodeHeader(frame *Frame, target interface{}) error {
	return json.Unmarshal(frame.Header, target)
}
