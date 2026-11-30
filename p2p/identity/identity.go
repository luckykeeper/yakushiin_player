package identity

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base32"
	"encoding/base64"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	keyFileName    = "noa_p2p_identity.key"
	authDomain     = "noa-p2p-auth-v2:"
	base32Alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567"
)

type Identity struct {
	privateKey ed25519.PrivateKey
	publicKey  ed25519.PublicKey
	deviceID   string
}

type PublicInfo struct {
	DeviceID  string `json:"deviceId"`
	PublicKey string `json:"publicKey"`
	Name      string `json:"name"`
}

func LoadOrCreate(dir string) (*Identity, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, keyFileName)
	raw, err := os.ReadFile(path)
	if err != nil {
		if !os.IsNotExist(err) {
			return nil, err
		}
		pub, priv, err := ed25519.GenerateKey(rand.Reader)
		if err != nil {
			return nil, err
		}
		if err := os.WriteFile(path, priv, 0o600); err != nil {
			return nil, err
		}
		return FromPrivateKey(priv, pub)
	}
	if len(raw) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("invalid identity key length: %d", len(raw))
	}
	return FromPrivateKey(ed25519.PrivateKey(raw), nil)
}

func FromPrivateKey(priv ed25519.PrivateKey, pub ed25519.PublicKey) (*Identity, error) {
	if len(priv) != ed25519.PrivateKeySize {
		return nil, fmt.Errorf("invalid private key length: %d", len(priv))
	}
	if pub == nil {
		pub = priv.Public().(ed25519.PublicKey)
	}
	return &Identity{privateKey: priv, publicKey: pub, deviceID: DeviceIDFromPublicKey(pub)}, nil
}

func DeviceIDFromPublicKey(pub ed25519.PublicKey) string {
	sum := sha256.Sum256(pub)
	raw := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sum[:])
	return chunkify(luhnify(raw))
}

func (i *Identity) DeviceID() string {
	return i.deviceID
}

func (i *Identity) Public() PublicInfo {
	return PublicInfo{DeviceID: i.deviceID, PublicKey: i.PublicKeyBase64()}
}

func (i *Identity) PublicKeyBase64() string {
	der, err := x509.MarshalPKIXPublicKey(i.publicKey)
	if err != nil {
		return ""
	}
	return base64.StdEncoding.EncodeToString(der)
}

func (i *Identity) TLSCertificate() (tls.Certificate, error) {
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return tls.Certificate{}, err
	}
	tmpl := x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "noa-p2p"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
		DNSNames:              []string{"localhost"},
		IPAddresses:           []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback},
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, i.publicKey, i.privateKey)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: i.privateKey}, nil
}

func ParsePublicKey(raw string) (ed25519.PublicKey, error) {
	der, err := base64.StdEncoding.DecodeString(strings.TrimSpace(raw))
	if err != nil {
		return nil, err
	}
	pub, err := x509.ParsePKIXPublicKey(der)
	if err != nil {
		return nil, err
	}
	edPub, ok := pub.(ed25519.PublicKey)
	if !ok {
		return nil, fmt.Errorf("public key is not ed25519")
	}
	return edPub, nil
}

func (i *Identity) Sign(nonce, name string) string {
	payload := authDomain + nonce + "|" + i.deviceID + "|" + i.PublicKeyBase64() + "|" + name
	return base64.StdEncoding.EncodeToString(ed25519.Sign(i.privateKey, []byte(payload)))
}

func (i *Identity) SignBytes(payload []byte) []byte {
	return ed25519.Sign(i.privateKey, payload)
}

func VerifyBytes(pub ed25519.PublicKey, payload, signature []byte) error {
	if len(pub) != ed25519.PublicKeySize {
		return fmt.Errorf("invalid public key length: %d", len(pub))
	}
	if !ed25519.Verify(pub, payload, signature) {
		return fmt.Errorf("signature verification failed")
	}
	return nil
}

func Verify(pub ed25519.PublicKey, deviceID, nonce, name, signature string) error {
	if DeviceIDFromPublicKey(pub) != deviceID {
		return fmt.Errorf("device id mismatch")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(signature))
	if err != nil {
		return err
	}
	payload := authDomain + nonce + "|" + deviceID + "|" + base64.StdEncoding.EncodeToString(mustMarshalPKIX(pub)) + "|" + name
	if !ed25519.Verify(pub, []byte(payload), raw) {
		return fmt.Errorf("signature verification failed")
	}
	return nil
}

func mustMarshalPKIX(pub ed25519.PublicKey) []byte {
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		return nil
	}
	return der
}

func DeviceIDBytes(deviceID string) ([]byte, error) {
	s := strings.ToUpper(strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(deviceID), "-", ""), " ", ""))
	s = untypeoify(s)
	if len(s) != 56 {
		return nil, fmt.Errorf("invalid device id length: %d", len(s))
	}
	raw := make([]byte, 0, 52)
	for i := 0; i < 4; i++ {
		group := s[i*14 : i*14+13]
		check := s[i*14+13]
		if luhn32(group) != check {
			return nil, fmt.Errorf("invalid device id check digit")
		}
		raw = append(raw, group...)
	}
	decoded, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(string(raw))
	if err != nil {
		return nil, err
	}
	if len(decoded) != sha256.Size {
		return nil, fmt.Errorf("invalid device id byte length: %d", len(decoded))
	}
	return decoded, nil
}

func luhnify(s string) string {
	res := make([]byte, 0, 56)
	for i := 0; i < 4; i++ {
		part := s[i*13 : i*13+13]
		res = append(res, part...)
		res = append(res, luhn32(part))
	}
	return string(res)
}

func luhn32(s string) byte {
	factor := 1
	sum := 0
	for i := 0; i < len(s); i++ {
		codepoint := strings.IndexByte(base32Alphabet, s[i])
		if codepoint < 0 {
			return 0
		}
		addend := factor * codepoint
		if factor == 2 {
			factor = 1
		} else {
			factor = 2
		}
		addend = (addend / 32) + (addend % 32)
		sum += addend
	}
	return base32Alphabet[(32-sum%32)%32]
}

func chunkify(s string) string {
	chunks := len(s) / 7
	res := make([]byte, 0, chunks*8)
	for i := 0; i < chunks; i++ {
		if i > 0 {
			res = append(res, '-')
		}
		res = append(res, s[i*7:i*7+7]...)
	}
	return string(res)
}

func untypeoify(s string) string {
	s = strings.ReplaceAll(s, "0", "O")
	s = strings.ReplaceAll(s, "1", "I")
	s = strings.ReplaceAll(s, "8", "B")
	return s
}
