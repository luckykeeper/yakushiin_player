package core

import (
	"context"
	"errors"
	"net"
	"reflect"
	"sync"
	"testing"
	"time"

	"noaHandler/p2p/discovery"
	"noaHandler/p2p/identity"
	"noaHandler/p2p/protocol"
)

func TestBuildCandidatesCoversAllDirectBuckets(t *testing.T) {
	candidates := buildCandidates([]string{
		"192.168.1.20:22000",
		"192.168.1.20:22000",
		"8.8.8.8:22000",
		"bad-address",
		"0.0.0.0:22000",
		"127.0.0.1:0",
	})
	if len(candidates) != 4 {
		t.Fatalf("candidate count = %d, want 4: %+v", len(candidates), candidates)
	}
	counts := map[connKind]int{}
	for _, cand := range candidates {
		counts[cand.kind]++
	}
	for _, kind := range directKinds {
		if counts[kind] != 1 {
			t.Fatalf("kind %s count = %d, want 1", kindString(kind), counts[kind])
		}
	}
	order := []connKind{connKindTCPLAN, connKindQUICLAN, connKindTCPWAN, connKindQUICWAN}
	for i := 1; i < len(order); i++ {
		if priority(order[i-1]) >= priority(order[i]) {
			t.Fatalf("priority order broken: %s >= %s", kindString(order[i-1]), kindString(order[i]))
		}
	}
}

func TestMergeAddressesDedupesAndNormalizes(t *testing.T) {
	got := mergeAddresses(
		[]string{"1.2.3.4:22000", " 5.6.7.8:22000 ", "1.2.3.4:22000", "", "bad"},
		[]string{"5.6.7.8:22000", "9.10.11.12:22000", "1.2.3.4:0"},
	)
	want := []string{"1.2.3.4:22000", "5.6.7.8:22000", "9.10.11.12:22000"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("mergeAddresses = %v, want %v", got, want)
	}
}

func TestBackoffDelaySchedule(t *testing.T) {
	cases := []struct {
		failures int
		want     time.Duration
	}{
		{0, 0}, {1, time.Second}, {2, time.Second}, {3, 2 * time.Second},
		{4, 4 * time.Second}, {5, 4 * time.Second}, {6, 8 * time.Second},
		{7, 8 * time.Second}, {8, 16 * time.Second}, {9, 64 * time.Second},
		{10, 64 * time.Second},
	}
	for _, item := range cases {
		if got := backoffDelay(item.failures); got != item.want {
			t.Fatalf("backoffDelay(%d) = %s, want %s", item.failures, got, item.want)
		}
	}
}

func TestSelfConnectionSkipped(t *testing.T) {
	m := NewManager()
	m.deviceID = "self"
	if err := m.handlePeers([]protocol.PeerInfo{
		{DeviceID: "self"},
		{DeviceID: "peer", Addresses: []string{"1.2.3.4:22000"}},
	}); err != nil {
		t.Fatal(err)
	}
	m.mu.RLock()
	peers := append([]string(nil), m.status.Peers...)
	_, hasSelfState := m.states["self"]
	_, hasSelfPeer := m.peerTypes["self"]
	m.mu.RUnlock()
	if !reflect.DeepEqual(peers, []string{"peer"}) {
		t.Fatalf("status peers = %v, want [peer]", peers)
	}
	if hasSelfState || hasSelfPeer {
		t.Fatal("self peer was recorded")
	}

	m.onDiscoveryPeer(discovery.Announce{DeviceID: "self", Addresses: []string{"1.2.3.4:22000"}})
	m.mu.RLock()
	_, hasSelfDiscovered := m.discovered["self"]
	m.mu.RUnlock()
	if hasSelfDiscovered {
		t.Fatal("self discovery address was recorded")
	}
}

type fakeConnector struct {
	mu       sync.Mutex
	tcpErr   map[string]error
	quicErr  map[string]error
	relayErr error
	calls    []string
	conns    []net.Conn
}

func newFakeConnector() *fakeConnector {
	return &fakeConnector{tcpErr: map[string]error{}, quicErr: map[string]error{}}
}

func (f *fakeConnector) record(call string) {
	f.mu.Lock()
	f.calls = append(f.calls, call)
	f.mu.Unlock()
}

func (f *fakeConnector) newConn() net.Conn {
	left, _ := net.Pipe()
	f.mu.Lock()
	f.conns = append(f.conns, left)
	f.mu.Unlock()
	return left
}

func (f *fakeConnector) dialTCP(_ context.Context, address string, _ int) (net.Conn, error) {
	f.record("tcp:" + address)
	if err := f.tcpErr[address]; err != nil {
		return nil, err
	}
	return f.newConn(), nil
}

func (f *fakeConnector) dialQUIC(_ context.Context, address string, _ *identity.Identity) (net.Conn, error) {
	f.record("quic:" + address)
	if err := f.quicErr[address]; err != nil {
		return nil, err
	}
	return f.newConn(), nil
}

func (f *fakeConnector) dialHolePunch(_ context.Context, peerID string) (net.Conn, error) {
	f.record("holepunch:" + peerID)
	return nil, errors.New("holepunch disabled in test")
}

func (f *fakeConnector) dialRelay(_ context.Context, peerID string) (net.Conn, error) {
	f.record("relay:" + peerID)
	if f.relayErr != nil {
		return nil, f.relayErr
	}
	return f.newConn(), nil
}

func (f *fakeConnector) snapshotCalls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func (f *fakeConnector) closeAll() {
	f.mu.Lock()
	conns := append([]net.Conn(nil), f.conns...)
	f.mu.Unlock()
	for _, conn := range conns {
		_ = conn.Close()
	}
}

func newPriorityManager(f peerConnector) *Manager {
	m := NewManager()
	m.ctx = context.Background()
	m.deviceID = "self"
	m.port = 22000
	m.dialer = f
	return m
}

func priorityCandidates() []candidate {
	return []candidate{
		{address: "192.168.1.2:22000", kind: connKindTCPLAN},
		{address: "192.168.1.2:22000", kind: connKindQUICLAN},
		{address: "8.8.8.8:22000", kind: connKindTCPWAN},
		{address: "8.8.8.8:22000", kind: connKindQUICWAN},
	}
}

func runDialBuckets(m *Manager, candidates []candidate) {
	state := &peerState{
		attempt:  1,
		failures: map[connKind]int{},
		nextTry:  map[connKind]time.Time{},
	}
	m.dialBuckets(context.Background(), 1, "peer", state, candidates)
}

func TestDialBucketsStopsAtFirstSuccessfulPriority(t *testing.T) {
	cases := []struct {
		name       string
		setup      func(*fakeConnector)
		wantKind   connKind
		wantAbsent []string
	}{
		{
			name:     "tcp lan wins",
			setup:    func(f *fakeConnector) {},
			wantKind: connKindTCPLAN,
			wantAbsent: []string{
				"quic:192.168.1.2:22000", "tcp:8.8.8.8:22000", "quic:8.8.8.8:22000", "relay:peer",
			},
		},
		{
			name: "quic lan after tcp lan fails",
			setup: func(f *fakeConnector) {
				f.tcpErr["192.168.1.2:22000"] = errors.New("tcp lan refused")
			},
			wantKind: connKindQUICLAN,
			wantAbsent: []string{
				"tcp:8.8.8.8:22000", "quic:8.8.8.8:22000", "relay:peer",
			},
		},
		{
			name: "relay after all direct fail",
			setup: func(f *fakeConnector) {
				f.tcpErr["192.168.1.2:22000"] = errors.New("tcp lan refused")
				f.quicErr["192.168.1.2:22000"] = errors.New("quic lan refused")
				f.tcpErr["8.8.8.8:22000"] = errors.New("tcp wan refused")
				f.quicErr["8.8.8.8:22000"] = errors.New("quic wan refused")
			},
			wantKind:   connKindRelay,
			wantAbsent: []string{},
		},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			connector := newFakeConnector()
			defer connector.closeAll()
			item.setup(connector)
			m := newPriorityManager(connector)
			runDialBuckets(m, priorityCandidates())
			link := m.links["peer"]
			if link == nil {
				t.Fatal("no link installed")
			}
			if link.kind != item.wantKind {
				t.Fatalf("kind = %s, want %s", kindString(link.kind), kindString(item.wantKind))
			}
			calls := connector.snapshotCalls()
			for _, absent := range item.wantAbsent {
				for _, call := range calls {
					if call == absent {
						t.Fatalf("unexpected dial %q in %v", absent, calls)
					}
				}
			}
		})
	}
}

type gatedConnector struct {
	fakeConnector
	gate chan struct{}
	seen chan struct{}
}

func (g *gatedConnector) dialTCP(ctx context.Context, address string, port int) (net.Conn, error) {
	g.record("tcp:" + address)
	select {
	case g.seen <- struct{}{}:
	default:
	}
	select {
	case <-g.gate:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if address == "192.168.1.2:22000" {
		return nil, errors.New("first refused")
	}
	return g.newConn(), nil
}

func TestDialBucketFirstSuccessWins(t *testing.T) {
	connector := &gatedConnector{
		fakeConnector: fakeConnector{tcpErr: map[string]error{}, quicErr: map[string]error{}},
		gate:          make(chan struct{}),
		seen:          make(chan struct{}, 2),
	}
	defer connector.closeAll()
	go func() {
		<-connector.seen
		<-connector.seen
		close(connector.gate)
	}()
	m := newPriorityManager(connector)
	candidates := []candidate{
		{address: "192.168.1.2:22000", kind: connKindTCPLAN},
		{address: "192.168.1.3:22000", kind: connKindTCPLAN},
	}
	runDialBuckets(m, candidates)
	link := m.links["peer"]
	if link == nil || link.kind != connKindTCPLAN {
		t.Fatalf("link = %+v, want tcp lan", link)
	}
	if calls := connector.snapshotCalls(); len(calls) != 2 {
		t.Fatalf("calls = %v, want 2 concurrent dials", calls)
	}
}

func TestBetterConnectionReplacesWorse(t *testing.T) {
	connector := newFakeConnector()
	defer connector.closeAll()
	m := newPriorityManager(connector)
	m.links["peer"] = newPeerLink("peer", connKindRelay, connector.newConn())
	runDialBuckets(m, priorityCandidates())
	link := m.links["peer"]
	if link == nil || link.kind != connKindTCPLAN {
		t.Fatalf("kind = %v, want tcp lan", link)
	}

	callsBefore := len(connector.snapshotCalls())
	runDialBuckets(m, priorityCandidates())
	if callsAfter := len(connector.snapshotCalls()); callsAfter != callsBefore {
		t.Fatalf("redialed with better link: %d -> %d", callsBefore, callsAfter)
	}
}

func TestFailureBackoffRecorded(t *testing.T) {
	connector := newFakeConnector()
	defer connector.closeAll()
	connector.relayErr = errors.New("relay unavailable")
	m := newPriorityManager(connector)
	state := &peerState{
		attempt:  1,
		failures: map[connKind]int{},
		nextTry:  map[connKind]time.Time{},
	}
	m.dialBuckets(context.Background(), 1, "peer", state, nil)
	state.mu.Lock()
	failures := state.failures[connKindRelay]
	next := state.nextTry[connKindRelay]
	state.mu.Unlock()
	if failures != 1 || next.IsZero() {
		t.Fatalf("failures = %d, next = %v", failures, next)
	}
}

func TestCandidatesForMergesDiscoveryAddresses(t *testing.T) {
	m := NewManager()
	m.deviceID = "self"
	m.peers = []protocol.PeerInfo{{DeviceID: "peer", Addresses: []string{"192.168.1.2:22000"}}}
	m.discovered["peer"] = []string{"192.168.1.2:22000", "8.8.8.8:22000"}
	candidates := m.candidatesFor("peer")
	counts := map[connKind]int{}
	for _, cand := range candidates {
		counts[cand.kind]++
	}
	if len(candidates) != 4 {
		t.Fatalf("candidates = %+v, want 4", candidates)
	}
	if counts[connKindTCPLAN] != 1 || counts[connKindTCPWAN] != 1 {
		t.Fatalf("counts = %v", counts)
	}
}

func TestInboundSelfAddressSkipped(t *testing.T) {
	m := NewManager()
	m.deviceID = "self"
	m.port = 22000
	m.localIPs = []net.IP{net.ParseIP("192.168.1.5")}
	addr := &net.TCPAddr{IP: net.ParseIP("192.168.1.5"), Port: 22000}
	if !m.isSelfAddress(addr) {
		t.Fatal("expected self address")
	}
	other := &net.TCPAddr{IP: net.ParseIP("192.168.1.9"), Port: 22000}
	if m.isSelfAddress(other) {
		t.Fatal("unexpected self address")
	}
}

func TestHandlePeerAddrMergesAddresses(t *testing.T) {
	m := NewManager()
	m.deviceID = "self"
	msg := protocol.SignalMessage{
		Type: protocol.TypePeerAddr, From: "peer",
		Addresses: []string{"192.168.1.7:22000"}, NatType: "full-cone",
	}
	if err := m.handlePeerAddr(msg); err != nil {
		t.Fatal(err)
	}
	m.mu.RLock()
	got := append([]string(nil), m.discovered["peer"]...)
	m.mu.RUnlock()
	if !reflect.DeepEqual(got, []string{"192.168.1.7:22000"}) {
		t.Fatalf("discovered = %v", got)
	}
	msg.From = "self"
	msg.Addresses = []string{"9.9.9.9:22000"}
	if err := m.handlePeerAddr(msg); err != nil {
		t.Fatal(err)
	}
	m.mu.RLock()
	got = append([]string(nil), m.discovered["self"]...)
	m.mu.RUnlock()
	if len(got) != 0 {
		t.Fatalf("self address recorded: %v", got)
	}
}
