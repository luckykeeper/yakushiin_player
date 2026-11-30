package discovery

import (
	"fmt"

	"google.golang.org/protobuf/encoding/protowire"
)

const Magic uint32 = 0x4E4F4156

type Announce struct {
	DeviceID        string   `json:"deviceId"`
	Name            string   `json:"name"`
	Addresses       []string `json:"addresses"`
	InstanceID      int64    `json:"instanceId"`
	ProtocolVersion uint32   `json:"protocolVersion"`
}

func Marshal(a Announce) []byte {
	buf := protowire.AppendTag(nil, 1, protowire.BytesType)
	buf = protowire.AppendString(buf, a.DeviceID)
	buf = protowire.AppendTag(buf, 2, protowire.BytesType)
	buf = protowire.AppendString(buf, a.Name)
	for _, addr := range a.Addresses {
		buf = protowire.AppendTag(buf, 3, protowire.BytesType)
		buf = protowire.AppendString(buf, addr)
	}
	buf = protowire.AppendTag(buf, 4, protowire.VarintType)
	buf = protowire.AppendVarint(buf, uint64(a.InstanceID))
	buf = protowire.AppendTag(buf, 5, protowire.VarintType)
	buf = protowire.AppendVarint(buf, uint64(a.ProtocolVersion))
	return buf
}

func Unmarshal(raw []byte) (Announce, error) {
	var a Announce
	for len(raw) > 0 {
		num, typ, n := protowire.ConsumeTag(raw)
		if n < 0 {
			return a, protowire.ParseError(n)
		}
		raw = raw[n:]
		switch {
		case num == 1 && typ == protowire.BytesType:
			v, m := protowire.ConsumeString(raw)
			if m < 0 {
				return a, protowire.ParseError(m)
			}
			a.DeviceID = v
			raw = raw[m:]
		case num == 2 && typ == protowire.BytesType:
			v, m := protowire.ConsumeString(raw)
			if m < 0 {
				return a, protowire.ParseError(m)
			}
			a.Name = v
			raw = raw[m:]
		case num == 3 && typ == protowire.BytesType:
			v, m := protowire.ConsumeString(raw)
			if m < 0 {
				return a, protowire.ParseError(m)
			}
			a.Addresses = append(a.Addresses, v)
			raw = raw[m:]
		case num == 4 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(raw)
			if m < 0 {
				return a, protowire.ParseError(m)
			}
			a.InstanceID = int64(v)
			raw = raw[m:]
		case num == 5 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(raw)
			if m < 0 {
				return a, protowire.ParseError(m)
			}
			a.ProtocolVersion = uint32(v)
			raw = raw[m:]
		default:
			m := protowire.ConsumeFieldValue(num, typ, raw)
			if m < 0 {
				return a, protowire.ParseError(m)
			}
			raw = raw[m:]
		}
	}
	if a.DeviceID == "" {
		return a, fmt.Errorf("announce missing device id")
	}
	return a, nil
}

func Enframe(a Announce) []byte {
	payload := Marshal(a)
	buf := make([]byte, 0, 6+len(payload))
	buf = protowire.AppendFixed32(buf, Magic)
	buf = protowire.AppendVarint(buf, uint64(len(payload)))
	return append(buf, payload...)
}

func Deframe(raw []byte) (Announce, error) {
	magic, magicLen := protowire.ConsumeFixed32(raw)
	if magicLen < 0 {
		return Announce{}, protowire.ParseError(magicLen)
	}
	if magic != Magic {
		return Announce{}, fmt.Errorf("invalid announce magic")
	}
	length, lengthLen := protowire.ConsumeVarint(raw[magicLen:])
	if lengthLen < 0 {
		return Announce{}, protowire.ParseError(lengthLen)
	}
	start := magicLen + lengthLen
	end := start + int(length)
	if length > uint64(len(raw)-start) {
		return Announce{}, fmt.Errorf("announce length mismatch")
	}
	return Unmarshal(raw[start:end])
}
