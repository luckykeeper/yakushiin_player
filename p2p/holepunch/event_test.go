package holepunch

import (
	"context"
	"errors"
	"fmt"
	"net"
	"testing"
	"time"

	"noaHandler/p2p/nat"
)

func TestEventStructAndStrategies(t *testing.T) {
	ev := Event{
		Protocol:    "udp",
		Strategy:    "cone_to_cone",
		TID:         42,
		LocalMapped: "1.2.3.4:1000",
		Remote:      "5.6.7.8:2000",
		Success:     true,
		Detail:      "ok",
	}
	if ev.Protocol != "udp" || ev.Strategy != "cone_to_cone" || ev.TID != 42 ||
		ev.LocalMapped != "1.2.3.4:1000" || ev.Remote != "5.6.7.8:2000" ||
		!ev.Success || ev.Detail != "ok" {
		t.Fatalf("unexpected event: %+v", ev)
	}

	want := map[udpStrategy]string{
		stratConeToCone:       "cone_to_cone",
		stratSymToCone:        "sym_to_cone",
		stratEasySymToEasySym: "easy_sym_to_easy_sym",
		stratHardSym:          "hard_sym",
		stratConeToSym:        "cone_to_sym",
	}
	for strategy, name := range want {
		if got := strategy.String(); got != name {
			t.Fatalf("strategy %d = %q, want %q", strategy, got, name)
		}
	}
	if strategyTCPSamePortString != "tcp_same_port" {
		t.Fatalf("tcp strategy = %q", strategyTCPSamePortString)
	}
}

func TestUDPEventsStartAndSuccess(t *testing.T) {
	portA, portB := freeUDPPort(t), freeUDPPort(t)
	ip := net.ParseIP("127.0.0.1")
	epA := Endpoint{IP: ip, Port: portA}
	epB := Endpoint{IP: ip, Port: portB}
	infoA := nat.Info{Type: nat.FullCone, PublicIP: ip, MappedPorts: []int{portA}}
	infoB := nat.Info{Type: nat.FullCone, PublicIP: ip, MappedPorts: []int{portB}}
	peerA := PeerEndpoints{UDP: []Endpoint{epB}, Nat: infoB}
	peerB := PeerEndpoints{UDP: []Endpoint{epA}, Nat: infoA}
	exA, exB := pairedExchange()

	var events []Event
	onEvent := func(ev Event) { events = append(events, ev) }

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	type result struct {
		conn net.Conn
		err  error
	}
	chA := make(chan result, 1)
	chB := make(chan result, 1)
	go func() {
		c, err := UDPWithEvent(ctx, portA, infoA, peerA, exA, onEvent)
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

	if len(events) < 2 {
		t.Fatalf("expected at least 2 events, got %d: %+v", len(events), events)
	}
	start := events[0]
	if start.Protocol != "udp" || start.Strategy != "cone_to_cone" || start.Success ||
		start.Detail != "start" || start.TID == 0 {
		t.Fatalf("unexpected start event: %+v", start)
	}
	last := events[len(events)-1]
	if !last.Success || last.Protocol != "udp" || last.Strategy != "cone_to_cone" ||
		last.TID != start.TID || last.TID == 0 {
		t.Fatalf("unexpected success event: %+v", last)
	}
	if last.LocalMapped == "" || last.Remote == "" {
		t.Fatalf("success event missing addresses: %+v", last)
	}
}

func TestUDPEventFailure(t *testing.T) {
	port := freeUDPPort(t)
	var events []Event
	onEvent := func(ev Event) { events = append(events, ev) }
	ex := func(context.Context, map[string]any) (map[string]any, error) {
		return nil, errors.New("boom")
	}
	info := nat.Info{Type: nat.FullCone}
	_, err := UDPWithEvent(context.Background(), port, info, PeerEndpoints{Nat: info}, ex, onEvent)
	if err == nil {
		t.Fatal("expected exchange error")
	}
	if len(events) != 2 {
		t.Fatalf("expected start and failure events, got %d: %+v", len(events), events)
	}
	if events[0].Detail != "start" || events[0].Success {
		t.Fatalf("unexpected first event: %+v", events[0])
	}
	if events[1].Success || events[1].Detail == "" || events[1].Protocol != "udp" {
		t.Fatalf("unexpected failure event: %+v", events[1])
	}
}

func freeTCPPort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func TestTCPWithEventDialSuccess(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	targetPort := ln.Addr().(*net.TCPAddr).Port
	go func() {
		c, err := ln.Accept()
		if err == nil {
			defer c.Close()
		}
	}()

	localPort := freeTCPPort(t)
	var events []Event
	onEvent := func(ev Event) { events = append(events, ev) }
	ex := func(context.Context, map[string]any) (map[string]any, error) { return nil, nil }
	peer := PeerEndpoints{
		TCP: []Endpoint{{IP: net.ParseIP("127.0.0.1"), Port: targetPort}},
		Nat: nat.Info{Type: nat.FullCone},
	}
	conn, err := TCPWithEvent(context.Background(), localPort, nat.Info{Type: nat.FullCone}, peer, ex, onEvent)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	if len(events) != 1 {
		t.Fatalf("expected one success event, got %d: %+v", len(events), events)
	}
	ev := events[0]
	if ev.Protocol != "tcp" || ev.Strategy != "tcp_same_port" || !ev.Success || ev.TID == 0 {
		t.Fatalf("unexpected tcp event: %+v", ev)
	}
	if ev.LocalMapped == "" || ev.Remote == "" {
		t.Fatalf("tcp event missing addresses: %+v", ev)
	}
}

func TestTCPWithEventAcceptSuccess(t *testing.T) {
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closedPort := probe.Addr().(*net.TCPAddr).Port
	_ = probe.Close()

	localPort := freeTCPPort(t)
	var events []Event
	onEvent := func(ev Event) { events = append(events, ev) }
	ex := func(context.Context, map[string]any) (map[string]any, error) { return nil, nil }
	peer := PeerEndpoints{
		TCP: []Endpoint{{IP: net.ParseIP("127.0.0.1"), Port: closedPort}},
		Nat: nat.Info{Type: nat.FullCone},
	}
	done := make(chan net.Conn, 1)
	go func() {
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", localPort), 200*time.Millisecond)
			if err == nil {
				done <- c
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		done <- nil
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	conn, err := TCPWithEvent(ctx, localPort, nat.Info{Type: nat.FullCone}, peer, ex, onEvent)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	remote := <-done
	if remote != nil {
		defer remote.Close()
	}

	if len(events) != 1 {
		t.Fatalf("expected one success event, got %d: %+v", len(events), events)
	}
	ev := events[0]
	if ev.Protocol != "tcp" || ev.Strategy != "tcp_same_port" || !ev.Success || ev.TID == 0 {
		t.Fatalf("unexpected tcp accept event: %+v", ev)
	}
}
