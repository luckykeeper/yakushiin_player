package relay

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"sync"

	"golang.org/x/crypto/curve25519"
	"golang.org/x/crypto/hkdf"
)

const (
	Magic          uint32 = 0x4E4F5252
	FrameTypeData  uint8  = 1
	FrameTypeClose uint8  = 2

	FrameLimit      = 64 * 1024
	frameHeaderSize = 6
	seqSize         = 4
	epochSize       = 8
	keySize         = 32
	gcmTagSize      = 16

	RoleInitiator = "initiator"
	RoleResponder = "responder"
	signContext   = "noa-p2p-relay-v1:"
	deriveContext = "noa-p2p-relay-v1|"
)

var ErrReplay = errors.New("relay: replay or out-of-order sequence")

type Frame struct {
	Type      uint8
	SessionID string
	Payload   []byte
}

func EncodeFrame(frameType uint8, sessionID string, payload []byte) ([]byte, error) {
	sid := []byte(sessionID)
	if len(sid) == 0 || len(sid) > 255 {
		return nil, fmt.Errorf("relay: invalid session id length %d", len(sid))
	}
	if frameHeaderSize+len(sid)+len(payload) > FrameLimit {
		return nil, fmt.Errorf("relay: frame exceeds %d bytes", FrameLimit)
	}
	frame := make([]byte, frameHeaderSize+len(sid)+len(payload))
	binary.BigEndian.PutUint32(frame[0:4], Magic)
	frame[4] = frameType
	frame[5] = uint8(len(sid))
	copy(frame[frameHeaderSize:], sid)
	copy(frame[frameHeaderSize+len(sid):], payload)
	return frame, nil
}

func DecodeFrame(data []byte) (Frame, error) {
	var result Frame
	if len(data) < frameHeaderSize {
		return result, fmt.Errorf("relay: frame too short")
	}
	if binary.BigEndian.Uint32(data[0:4]) != Magic {
		return result, fmt.Errorf("relay: invalid magic")
	}
	sidLen := int(data[5])
	if sidLen == 0 || frameHeaderSize+sidLen > len(data) {
		return result, fmt.Errorf("relay: invalid session id length")
	}
	result.Type = data[4]
	result.SessionID = string(data[frameHeaderSize : frameHeaderSize+sidLen])
	result.Payload = data[frameHeaderSize+sidLen:]
	return result, nil
}

type KeyPair struct {
	private [keySize]byte
	public  [keySize]byte
}

func GenerateKeyPair() (*KeyPair, error) {
	kp := &KeyPair{}
	if _, err := rand.Read(kp.private[:]); err != nil {
		return nil, err
	}
	kp.private[0] &= 248
	kp.private[31] &= 127
	kp.private[31] |= 64
	pub, err := curve25519.X25519(kp.private[:], curve25519.Basepoint)
	if err != nil {
		return nil, err
	}
	copy(kp.public[:], pub)
	return kp, nil
}

func (k *KeyPair) PublicBytes() []byte {
	out := make([]byte, keySize)
	copy(out, k.public[:])
	return out
}

func EncodePublicKey(pub []byte) (string, error) {
	if len(pub) != keySize {
		return "", fmt.Errorf("relay: invalid ephemeral key length %d", len(pub))
	}
	return base64.StdEncoding.EncodeToString(pub), nil
}

func DecodePublicKey(raw string) ([]byte, error) {
	pub, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		return nil, err
	}
	if len(pub) != keySize {
		return nil, fmt.Errorf("relay: invalid ephemeral key length %d", len(pub))
	}
	return pub, nil
}

func SignPayload(sessionID, role string, ephemeralPub []byte) []byte {
	return []byte(signContext + sessionID + "|" + role + "|" + base64.StdEncoding.EncodeToString(ephemeralPub))
}

type Session struct {
	id       string
	aead     cipher.AEAD
	epoch    [epochSize]byte
	writeMu  sync.Mutex
	readMu   sync.Mutex
	writeSeq uint64
	lastSeq  uint64
	hasRead  bool
}

func NewInitiator(sessionID string, local *KeyPair, remotePub []byte) (*Session, error) {
	return newSession(sessionID, local, remotePub)
}

func NewResponder(sessionID string, local *KeyPair, remotePub []byte) (*Session, error) {
	return newSession(sessionID, local, remotePub)
}

func newSession(sessionID string, local *KeyPair, remotePub []byte) (*Session, error) {
	if sessionID == "" || local == nil || len(remotePub) != keySize {
		return nil, fmt.Errorf("relay: invalid key exchange parameters")
	}
	shared, err := curve25519.X25519(local.private[:], remotePub)
	if err != nil {
		return nil, err
	}
	material := make([]byte, keySize+epochSize)
	reader := hkdf.New(sha256.New, shared, nil, []byte(deriveContext+sessionID))
	if _, err := io.ReadFull(reader, material); err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(material[:keySize])
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	s := &Session{id: sessionID, aead: aead}
	copy(s.epoch[:], material[keySize:])
	return s, nil
}

func (s *Session) ID() string {
	return s.id
}

func (s *Session) MaxCiphertext() int {
	return FrameLimit - frameHeaderSize - len(s.id)
}

func (s *Session) MaxPlaintext() int {
	return s.MaxCiphertext() - seqSize - gcmTagSize
}

func (s *Session) Seal(plaintext []byte) ([]byte, error) {
	if len(plaintext) > s.MaxPlaintext() {
		return nil, fmt.Errorf("relay: plaintext too large %d", len(plaintext))
	}
	s.writeMu.Lock()
	seq := s.writeSeq
	if seq > math.MaxUint32 {
		s.writeMu.Unlock()
		return nil, fmt.Errorf("relay: sequence exhausted")
	}
	s.writeSeq++
	s.writeMu.Unlock()
	nonce := s.nonce(uint32(seq))
	out := make([]byte, seqSize, seqSize+len(plaintext)+gcmTagSize)
	binary.BigEndian.PutUint32(out, uint32(seq))
	return s.aead.Seal(out, nonce[:], plaintext, nil), nil
}

func (s *Session) Open(payload []byte) ([]byte, error) {
	if len(payload) < seqSize+gcmTagSize {
		return nil, fmt.Errorf("relay: ciphertext too short")
	}
	seq := binary.BigEndian.Uint32(payload[:seqSize])
	s.readMu.Lock()
	defer s.readMu.Unlock()
	if s.hasRead && uint64(seq) <= s.lastSeq {
		return nil, ErrReplay
	}
	nonce := s.nonce(seq)
	plaintext, err := s.aead.Open(nil, nonce[:], payload[seqSize:], nil)
	if err != nil {
		return nil, err
	}
	s.hasRead = true
	s.lastSeq = uint64(seq)
	return plaintext, nil
}

func (s *Session) nonce(seq uint32) [seqSize + epochSize]byte {
	var nonce [seqSize + epochSize]byte
	copy(nonce[:epochSize], s.epoch[:])
	binary.BigEndian.PutUint32(nonce[epochSize:], seq)
	return nonce
}
