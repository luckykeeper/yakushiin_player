package holepunch

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"net"
	"time"
)

const (
	packetMagic      uint32 = 0x484C4550
	packetVersion    byte   = 1
	packetSYN        byte   = 1
	packetSACK       byte   = 2
	packetHeaderSize        = 14
)

var (
	errShortPacket = errors.New("holepunch: short packet")
	errBadMagic    = errors.New("holepunch: bad magic")
	errBadVersion  = errors.New("holepunch: bad version")
	errBadKind     = errors.New("holepunch: bad packet kind")
)

func encodePacket(kind byte, tid uint64) []byte {
	buf := make([]byte, packetHeaderSize)
	binary.BigEndian.PutUint32(buf[0:4], packetMagic)
	buf[4] = packetVersion
	buf[5] = kind
	binary.BigEndian.PutUint64(buf[6:14], tid)
	return buf
}

func decodePacket(raw []byte) (byte, uint64, error) {
	if len(raw) < packetHeaderSize {
		return 0, 0, errShortPacket
	}
	if binary.BigEndian.Uint32(raw[0:4]) != packetMagic {
		return 0, 0, errBadMagic
	}
	if raw[4] != packetVersion {
		return 0, 0, errBadVersion
	}
	kind := raw[5]
	if kind != packetSYN && kind != packetSACK {
		return 0, 0, errBadKind
	}
	return kind, binary.BigEndian.Uint64(raw[6:14]), nil
}

func randomTID() uint64 {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return uint64(time.Now().UnixNano())
	}
	return binary.BigEndian.Uint64(b[:])
}

func acceptedTID(tid, local, peer uint64) bool {
	return tid == local || tid == peer
}

type udpHit struct {
	index  int
	tid    uint64
	remote *net.UDPAddr
}
