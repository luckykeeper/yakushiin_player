package nat

import (
	"context"
	"net"
	"sync"
	"testing"
	"time"

	"github.com/pion/stun/v4"
)

type fakeSTUN struct {
	conn      *net.UDPConn
	mapped    net.IP
	base      int
	slope     int
	mu        sync.Mutex
	firstPort int
}

func startFakeSTUN(t *testing.T, mapped net.IP, base, slope int) (*fakeSTUN, string) {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeSTUN{conn: conn, mapped: mapped, base: base, slope: slope}
	t.Cleanup(func() { _ = conn.Close() })
	go f.serve()
	return f, conn.LocalAddr().String()
}

func (f *fakeSTUN) serve() {
	buf := make([]byte, 1500)
	for {
		n, src, err := f.conn.ReadFromUDP(buf)
		if err != nil {
			return
		}
		if n < 20 {
			continue
		}
		var id [stun.TransactionIDSize]byte
		copy(id[:], buf[8:20])
		f.mu.Lock()
		if f.firstPort == 0 {
			f.firstPort = src.Port
		}
		port := f.base + (src.Port-f.firstPort)*f.slope
		f.mu.Unlock()
		if port < 1 || port > 65535 {
			continue
		}
		resp := stun.MustBuild(stun.BindingSuccess, stun.NewTransactionIDSetter(id), &stun.XORMappedAddress{IP: f.mapped, Port: port})
		_, _ = f.conn.WriteToUDP(resp.Raw, src)
	}
}

func twoFakeServers(t *testing.T, baseA, slopeA, baseB, slopeB int) []string {
	t.Helper()
	ip := net.IPv4(203, 0, 113, 7)
	_, a := startFakeSTUN(t, ip, baseA, slopeA)
	_, b := startFakeSTUN(t, ip, baseB, slopeB)
	return []string{a, b}
}

func TestDetectCone(t *testing.T) {
	servers := twoFakeServers(t, 40000, 0, 40000, 0)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	info := Detect(ctx, servers)
	if info.Type != FullCone {
		t.Fatalf("expected FullCone, got %s", info.Type)
	}
	if info.PublicIP == nil || info.PublicIP.String() != "203.0.113.7" {
		t.Fatalf("unexpected public IP: %v", info.PublicIP)
	}
	if len(info.MappedPorts) != 2 || info.MappedPorts[0] != 40000 || info.MappedPorts[1] != 40000 {
		t.Fatalf("unexpected mapped ports: %v", info.MappedPorts)
	}
}

func TestDetectSymmetricEasyInc(t *testing.T) {
	servers := twoFakeServers(t, 30000, 1, 30010, 0)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	info := Detect(ctx, servers)
	if info.Type != SymmetricEasyInc {
		t.Fatalf("expected SymmetricEasyInc, got %s", info.Type)
	}
}

func TestDetectSymmetricEasyDec(t *testing.T) {
	servers := twoFakeServers(t, 30000, -1, 30010, 0)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	info := Detect(ctx, servers)
	if info.Type != SymmetricEasyDec {
		t.Fatalf("expected SymmetricEasyDec, got %s", info.Type)
	}
}

func TestDetectSymmetricHard(t *testing.T) {
	servers := twoFakeServers(t, 30000, 200, 30010, 0)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	info := Detect(ctx, servers)
	if info.Type != Symmetric {
		t.Fatalf("expected Symmetric, got %s", info.Type)
	}
}

func TestDetectUnreachableReturnsUnknown(t *testing.T) {
	var servers []string
	for i := 0; i < 2; i++ {
		conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
		if err != nil {
			t.Fatal(err)
		}
		servers = append(servers, conn.LocalAddr().String())
		_ = conn.Close()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
	defer cancel()
	start := time.Now()
	info := Detect(ctx, servers)
	if info.Type != Unknown {
		t.Fatalf("expected Unknown, got %s", info.Type)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("Detect took too long: %s", time.Since(start))
	}
}

func TestMapPortsReturnsQuicklyWithoutGateway(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	start := time.Now()
	mappings := MapPorts(ctx, 22000)
	if elapsed := time.Since(start); elapsed > 6*time.Second {
		t.Fatalf("MapPorts took too long: %s", elapsed)
	}
	for _, m := range mappings {
		if m.InternalPort != 22000 {
			t.Fatalf("unexpected internal port: %d", m.InternalPort)
		}
	}
}

func TestClassify(t *testing.T) {
	cases := map[NATType]string{
		Unknown:          "unknown",
		OpenInternet:     "open",
		NoPAT:            "nopat",
		FullCone:         "full-cone",
		Restricted:       "restricted",
		PortRestricted:   "port-restricted",
		SymmetricEasyInc: "easy-inc",
		SymmetricEasyDec: "easy-dec",
		Symmetric:        "symmetric",
		SymUdpFirewall:   "sym-udp-firewall",
	}
	for kind, want := range cases {
		if got := Classify(Info{Type: kind}); got != want {
			t.Fatalf("Classify(%s) = %s, want %s", kind, got, want)
		}
	}
}

func TestResolveServers(t *testing.T) {
	addrs := resolveServers([]string{"stun:127.0.0.1:3478", "127.0.0.1:3479"})
	if len(addrs) != 2 {
		t.Fatalf("expected 2 addresses, got %d", len(addrs))
	}
	if addrs[0].Port != 3478 || addrs[1].Port != 3479 {
		t.Fatalf("unexpected ports: %d, %d", addrs[0].Port, addrs[1].Port)
	}
}
