package holepunch

import (
	"context"
	"errors"
	"net"
	"strconv"
	"time"

	"noaHandler/p2p/nat"
	"noaHandler/p2p/transport"
)

const (
	tcpListenWait  = 10 * time.Second
	tcpDialTimeout = 2 * time.Second
)

func tcpPunch(ctx context.Context, localPort int, localNat nat.Info, peer PeerEndpoints, exchange func(context.Context, map[string]any) (map[string]any, error), onEvent func(Event)) (net.Conn, error) {
	if exchange == nil {
		return nil, errNilExchange
	}
	if ctx == nil {
		return nil, errors.New("holepunch: nil context")
	}
	if isSymmetric(localNat.Type) || isSymmetric(peer.Nat.Type) {
		return nil, errors.New("holepunch: symmetric TCP NAT unsupported")
	}
	if localPort < 1 || localPort > 65535 {
		return nil, errors.New("holepunch: invalid local port")
	}
	tid := randomTID()
	emitSuccess := func(conn net.Conn) {
		if conn == nil {
			return
		}
		emitEvent(onEvent, Event{
			Protocol:    protocolTCP,
			Strategy:    strategyTCPSamePortString,
			TID:         tid,
			LocalMapped: addrString(conn.LocalAddr()),
			Remote:      addrString(conn.RemoteAddr()),
			Success:     true,
		})
	}
	local := localEndpoints(localNat, localPort)
	req := helloRequest(tid, localNat, local, local, localPort, nil)
	req[KeyPort] = localPort
	if _, err := exchange(ctx, req); err != nil {
		return nil, err
	}
	if _, err := exchange(ctx, map[string]any{KeyAction: ActionStart, KeyPort: localPort}); err != nil {
		return nil, err
	}

	endpoints := peer.TCP
	if len(endpoints) == 0 {
		endpoints = localEndpoints(peer.Nat, 0)
	}
	for _, ep := range endpoints {
		if ep.IP == nil || ep.Port < 1 || ep.Port > 65535 {
			continue
		}
		dialCtx, cancel := context.WithTimeout(ctx, tcpDialTimeout)
		addr := net.JoinHostPort(ep.IP.String(), strconv.Itoa(ep.Port))
		conn, err := transport.DialTCP(dialCtx, addr, localPort)
		cancel()
		if err == nil {
			emitSuccess(conn)
			return conn, nil
		}
	}

	ln, err := transport.ListenTCP(localPort)
	if err != nil {
		return nil, err
	}
	defer ln.Close()

	waitCtx, cancel := context.WithTimeout(ctx, tcpListenWait)
	defer cancel()
	type acceptResult struct {
		conn net.Conn
		err  error
	}
	ch := make(chan acceptResult, 1)
	go func() {
		c, err := ln.Accept()
		ch <- acceptResult{conn: c, err: err}
	}()
	select {
	case r := <-ch:
		if r.err != nil {
			return nil, r.err
		}
		emitSuccess(r.conn)
		return r.conn, nil
	case <-waitCtx.Done():
		return nil, waitCtx.Err()
	}
}
