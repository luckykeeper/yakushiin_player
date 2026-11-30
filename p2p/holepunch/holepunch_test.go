package holepunch

import (
	"context"
	"math/rand"
	"net"
	"testing"
	"time"

	"noaHandler/p2p/nat"
)

func TestPacketCodec(t *testing.T) {
	tid := uint64(0x0102030405060708)
	for _, kind := range []byte{packetSYN, packetSACK} {
		raw := encodePacket(kind, tid)
		if len(raw) != packetHeaderSize {
			t.Fatalf("packet size = %d, want %d", len(raw), packetHeaderSize)
		}
		gotKind, gotTID, err := decodePacket(raw)
		if err != nil {
			t.Fatalf("decodePacket: %v", err)
		}
		if gotKind != kind || gotTID != tid {
			t.Fatalf("decodePacket = (%d,%d), want (%d,%d)", gotKind, gotTID, kind, tid)
		}
	}
	if _, _, err := decodePacket(nil); err == nil {
		t.Fatal("expected short packet error")
	}
	base := encodePacket(packetSYN, tid)
	badMagic := append([]byte(nil), base...)
	badMagic[0] ^= 0xff
	if _, _, err := decodePacket(badMagic); err == nil {
		t.Fatal("expected bad magic error")
	}
	badVersion := append([]byte(nil), base...)
	badVersion[4] = 9
	if _, _, err := decodePacket(badVersion); err == nil {
		t.Fatal("expected bad version error")
	}
	badKind := append([]byte(nil), base...)
	badKind[5] = 99
	if _, _, err := decodePacket(badKind); err == nil {
		t.Fatal("expected bad kind error")
	}
}

func TestAcceptedTID(t *testing.T) {
	const local, peer = uint64(111), uint64(222)
	if !acceptedTID(local, local, peer) || !acceptedTID(peer, local, peer) {
		t.Fatal("session TIDs must be accepted")
	}
	if acceptedTID(999, local, peer) {
		t.Fatal("foreign TID must be rejected")
	}
}

func TestEasySymPredictRange(t *testing.T) {
	ports := easySymPredict(40000, easySymPairSpan)
	if len(ports) != easySymPairSpan*2 {
		t.Fatalf("got %d ports, want %d", len(ports), easySymPairSpan*2)
	}
	want := map[int]bool{}
	for p := 40000 - easySymPairSpan; p <= 39999; p++ {
		want[p] = true
	}
	for p := 40001; p <= 40000+easySymPairSpan; p++ {
		want[p] = true
	}
	for i, p := range ports {
		if !want[p] {
			t.Fatalf("port %d at %d out of range", p, i)
		}
		delete(want, p)
		if i > 0 && ports[i] <= ports[i-1] {
			t.Fatalf("ports not ascending at %d: %d <= %d", i, ports[i], ports[i-1])
		}
	}
	if len(want) != 0 {
		t.Fatalf("%d expected ports missing", len(want))
	}
}

func TestEasySymPredictSpanAndClamp(t *testing.T) {
	ports := easySymPredict(40000, easySymSpan)
	if len(ports) != easySymSpan*2 {
		t.Fatalf("got %d ports, want %d", len(ports), easySymSpan*2)
	}
	clamped := easySymPredict(10, easySymSpan)
	seen := map[int]bool{}
	for _, p := range clamped {
		if p < 1 || p > 65535 {
			t.Fatalf("port out of bounds: %d", p)
		}
		if seen[p] {
			t.Fatalf("duplicate clamped port: %d", p)
		}
		seen[p] = true
	}
	if !seen[1] || !seen[10+easySymSpan] {
		t.Fatalf("missing clamped bounds: %v", seen)
	}
}

func TestShuffledPorts(t *testing.T) {
	rng := rand.New(rand.NewSource(7))
	ports := shuffledPorts(rng, 1000)
	if len(ports) != 1000 {
		t.Fatalf("got %d ports, want 1000", len(ports))
	}
	seen := map[int]bool{}
	for _, p := range ports {
		if p < 1 || p > 65535 {
			t.Fatalf("port out of range: %d", p)
		}
		if seen[p] {
			t.Fatalf("duplicate port: %d", p)
		}
		seen[p] = true
	}
	full := shuffledPorts(rand.New(rand.NewSource(9)), 65535)
	if len(full) != 65535 {
		t.Fatalf("full scan got %d ports", len(full))
	}
}

func TestConsecutivePortsAndWithBase(t *testing.T) {
	ports := consecutivePorts(22000, 5)
	if len(ports) != 5 || ports[0] != 22000 || ports[4] != 22004 {
		t.Fatalf("unexpected consecutive ports: %v", ports)
	}
	array := withBase([]int{30001, 30002}, 30000, 3)
	if len(array) != 3 || array[0] != 30000 || array[1] != 30001 || array[2] != 30002 {
		t.Fatalf("unexpected array: %v", array)
	}
	capped := withBase([]int{1, 2, 3, 4}, 9, 3)
	if len(capped) != 3 {
		t.Fatalf("array not capped: %v", capped)
	}
}

func TestSocketArrayHitIdentification(t *testing.T) {
	ports := consecutivePorts(30000, easySymSocketCount)
	remote := &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: ports[7]}
	for i, p := range ports {
		if got := indexOfPort(ports, p); got != i {
			t.Fatalf("indexOfPort(%d) = %d, want %d", p, got, i)
		}
	}
	if got := indexOfPort(ports, 39999); got != -1 {
		t.Fatalf("unexpected index for missing port: %d", got)
	}
	hit := udpHit{index: indexOfPort(ports, remote.Port), tid: 222, remote: remote}
	if hit.index != 7 || !acceptedTID(hit.tid, 111, 222) {
		t.Fatalf("hit not identified: %+v", hit)
	}
	if !sameUDPAddr(hit.remote, remote) {
		t.Fatal("remote address mismatch")
	}
}

func TestNextInterval(t *testing.T) {
	d := nextInterval(initialInterval)
	if d != 100*time.Millisecond {
		t.Fatalf("next interval = %s", d)
	}
	for i := 0; i < 20; i++ {
		d = nextInterval(d)
	}
	if d != maxInterval {
		t.Fatalf("backoff not capped: %s", d)
	}
}

func TestExchangeParsing(t *testing.T) {
	info := nat.Info{Type: nat.SymmetricEasyInc, PublicIP: net.ParseIP("203.0.113.7"), MappedPorts: []int{41000}}
	req := helloRequest(12345, info, []Endpoint{{IP: net.ParseIP("203.0.113.7"), Port: 41000}}, nil, 41000, []int{41000, 41001})
	if req[KeyAction] != ActionHello || req[KeyTID] != uint64(12345) {
		t.Fatalf("unexpected hello request: %v", req)
	}
	resp := map[string]any{
		KeyTID:   float64(54321),
		KeyIP:    "198.51.100.9",
		KeyNAT:   "full-cone",
		KeyUDP:   []any{"198.51.100.9:42000"},
		KeyTCP:   []any{map[string]any{"ip": "198.51.100.9", "port": float64(42001)}},
		KeyBase:  "42000",
		KeyArray: []any{float64(42000), float64(42001)},
	}
	pi := parsePeerInfo(resp)
	if pi.tid != 54321 || pi.base != 42000 {
		t.Fatalf("unexpected parsed base/tid: %+v", pi)
	}
	if len(pi.udp) != 1 || pi.udp[0].Port != 42000 || len(pi.tcp) != 1 || pi.tcp[0].Port != 42001 {
		t.Fatalf("unexpected parsed endpoints: %+v", pi)
	}
	if len(pi.array) != 2 || pi.array[0] != 42000 {
		t.Fatalf("unexpected parsed array: %v", pi.array)
	}
	pi = parsePeerInfo(nil)
	if pi.tid != 0 || pi.ip != nil {
		t.Fatalf("nil response must yield empty info: %+v", pi)
	}
}

func TestTCPSymmetricRejected(t *testing.T) {
	calls := 0
	ex := func(context.Context, map[string]any) (map[string]any, error) {
		calls++
		return nil, nil
	}
	_, err := TCP(context.Background(), 22000, nat.Info{Type: nat.Symmetric}, PeerEndpoints{Nat: nat.Info{Type: nat.FullCone}}, ex)
	if err == nil {
		t.Fatal("expected symmetric TCP error")
	}
	if calls != 0 {
		t.Fatalf("exchange must not be called, got %d calls", calls)
	}
}

func freeUDPPort(t *testing.T) int {
	t.Helper()
	conn, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero})
	if err != nil {
		t.Fatal(err)
	}
	port := conn.LocalAddr().(*net.UDPAddr).Port
	_ = conn.Close()
	return port
}

func pairedExchange() (func(context.Context, map[string]any) (map[string]any, error), func(context.Context, map[string]any) (map[string]any, error)) {
	a2b := make(chan map[string]any, 4)
	b2a := make(chan map[string]any, 4)
	a := func(ctx context.Context, req map[string]any) (map[string]any, error) {
		select {
		case a2b <- req:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		select {
		case r := <-b2a:
			return r, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	b := func(ctx context.Context, req map[string]any) (map[string]any, error) {
		select {
		case b2a <- req:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		select {
		case r := <-a2b:
			return r, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return a, b
}

func TestConeToConeLoopback(t *testing.T) {
	portA, portB := freeUDPPort(t), freeUDPPort(t)
	ip := net.ParseIP("127.0.0.1")
	epA := Endpoint{IP: ip, Port: portA}
	epB := Endpoint{IP: ip, Port: portB}
	infoA := nat.Info{Type: nat.FullCone, PublicIP: ip, MappedPorts: []int{portA}}
	infoB := nat.Info{Type: nat.FullCone, PublicIP: ip, MappedPorts: []int{portB}}
	peerA := PeerEndpoints{UDP: []Endpoint{epB}, Nat: infoB}
	peerB := PeerEndpoints{UDP: []Endpoint{epA}, Nat: infoA}
	exA, exB := pairedExchange()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	type result struct {
		conn net.Conn
		err  error
	}
	chA := make(chan result, 1)
	chB := make(chan result, 1)
	go func() {
		c, err := UDP(ctx, portA, infoA, peerA, exA)
		chA <- result{conn: c, err: err}
	}()
	go func() {
		c, err := UDP(ctx, portB, infoB, peerB, exB)
		chB <- result{conn: c, err: err}
	}()

	var ra, rb result
	select {
	case ra = <-chA:
	case <-ctx.Done():
		t.Fatal("peer A punch timed out")
	}
	select {
	case rb = <-chB:
	case <-ctx.Done():
		t.Fatal("peer B punch timed out")
	}
	if ra.err != nil || rb.err != nil {
		t.Fatalf("punch errors: A=%v B=%v", ra.err, rb.err)
	}
	defer ra.conn.Close()
	defer rb.conn.Close()

	payload := []byte("holepunch-ok")
	if _, err := ra.conn.Write(payload); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 64)
	_ = rb.conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	for {
		n, err := rb.conn.Read(buf)
		if err != nil {
			t.Fatal(err)
		}
		if string(buf[:n]) == string(payload) {
			break
		}
	}
}
