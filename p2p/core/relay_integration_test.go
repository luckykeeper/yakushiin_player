package core

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"noaHandler/p2p/identity"
	"noaHandler/p2p/protocol"
)

type fakeRelayClient struct {
	conn    *websocket.Conn
	role    string
	id      string
	writeMu sync.Mutex
}

func (c *fakeRelayClient) sendJSON(msg protocol.SignalMessage) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return c.conn.WriteJSON(msg)
}

func (c *fakeRelayClient) sendBinary(data []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return c.conn.WriteMessage(websocket.BinaryMessage, data)
}

type fakeRelayHub struct {
	mu        sync.Mutex
	clients   map[string]*fakeRelayClient
	sessionID string
	initiator string
}

func newFakeRelayHub() *fakeRelayHub {
	return &fakeRelayHub{clients: make(map[string]*fakeRelayClient)}
}

func (h *fakeRelayHub) get(role string) *fakeRelayClient {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.clients[role]
}

func (h *fakeRelayHub) peer(role string) *fakeRelayClient {
	if role == "initiator" {
		return h.get("responder")
	}
	return h.get("initiator")
}

func (h *fakeRelayHub) handler(w http.ResponseWriter, r *http.Request) {
	conn, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
	if err != nil {
		return
	}
	role := r.URL.Query().Get("role")
	client := &fakeRelayClient{conn: conn, role: role}
	h.mu.Lock()
	h.clients[role] = client
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		if h.clients[role] == client {
			delete(h.clients, role)
		}
		h.mu.Unlock()
		_ = conn.Close()
	}()
	nonce := "nonce-" + role
	if err := client.sendJSON(protocol.SignalMessage{Type: protocol.TypeChallenge, Nonce: nonce}); err != nil {
		return
	}
	var auth protocol.SignalMessage
	if err := conn.ReadJSON(&auth); err != nil || auth.Type != protocol.TypeAuth || auth.Nonce != nonce {
		return
	}
	client.id = auth.DeviceID
	if err := client.sendJSON(protocol.SignalMessage{Type: protocol.TypeAuthOK, DeviceID: client.id}); err != nil {
		return
	}
	for {
		messageType, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if messageType == websocket.BinaryMessage {
			if peer := h.peer(role); peer != nil {
				_ = peer.sendBinary(data)
			}
			continue
		}
		var msg protocol.SignalMessage
		if err := json.Unmarshal(data, &msg); err != nil {
			return
		}
		h.handleText(client, msg)
	}
}

func (h *fakeRelayHub) handleText(client *fakeRelayClient, msg protocol.SignalMessage) {
	switch msg.Type {
	case protocol.TypeRelayRequest:
		h.mu.Lock()
		h.sessionID = "integration-session-id"
		h.initiator = client.role
		h.mu.Unlock()
		if peer := h.peer(client.role); peer != nil {
			_ = peer.sendJSON(protocol.SignalMessage{
				Type: protocol.TypeRelayInvite, From: client.id, To: peer.id, SessionID: h.sessionID,
			})
		}
	case protocol.TypeRelayJoin:
		h.mu.Lock()
		sid := h.sessionID
		h.mu.Unlock()
		for _, role := range []string{"initiator", "responder"} {
			if target := h.get(role); target != nil {
				_ = target.sendJSON(protocol.SignalMessage{Type: protocol.TypeRelayJoinAck, SessionID: sid})
			}
		}
	case protocol.TypeRelayHello, protocol.TypeRelayHelloAck:
		if peer := h.peer(client.role); peer != nil {
			_ = peer.sendJSON(msg)
		}
	}
}

func newIntegrationManager(t *testing.T, ident *identity.Identity, wsURL, role string, peer *identity.Identity) *Manager {
	t.Helper()
	m := NewManager()
	m.identity = ident
	m.deviceID = ident.DeviceID()
	m.deviceName = role
	m.token = "token"
	m.gen = 1
	m.stopCh = make(chan struct{})
	m.status.Enabled = true
	m.peers = []protocol.PeerInfo{{
		DeviceID: peer.DeviceID(), PublicKey: peer.PublicKeyBase64(), MD5s: []string{"test"},
	}}
	conn, _, err := websocket.DefaultDialer.Dial(wsURL+"?role="+role, nil)
	if err != nil {
		t.Fatal(err)
	}
	m.conn = conn
	go m.readLoop(conn, m.stopCh, m.gen)
	t.Cleanup(func() {
		_ = conn.Close()
		close(m.stopCh)
	})
	return m
}

func waitForCondition(t *testing.T, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("condition not met before deadline")
}

func TestRelayHandshakeEndToEnd(t *testing.T) {
	initiatorIdent, err := identity.LoadOrCreate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	responderIdent, err := identity.LoadOrCreate(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	hub := newFakeRelayHub()
	server := httptest.NewServer(http.HandlerFunc(hub.handler))
	defer server.Close()

	wsURL := strings.Replace(server.URL, "http://", "ws://", 1)
	initiator := newIntegrationManager(t, initiatorIdent, wsURL, "initiator", responderIdent)
	responder := newIntegrationManager(t, responderIdent, wsURL, "responder", initiatorIdent)
	waitForCondition(t, func() bool {
		initiator.mu.RLock()
		a := initiator.status.Connected
		initiator.mu.RUnlock()
		responder.mu.RLock()
		b := responder.status.Connected
		responder.mu.RUnlock()
		return a && b
	})

	conn, err := initiator.RequestRelay(responderIdent.DeviceID())
	if err != nil {
		t.Fatal(err)
	}
	responder.mu.RLock()
	responderSession := responder.relayByPeer[initiatorIdent.DeviceID()]
	responder.mu.RUnlock()
	if responderSession == nil || responderSession.secret.Load() == nil {
		t.Fatal("responder session not ready")
	}
	initiator.mu.RLock()
	connectionType := initiator.connectionType
	initiator.mu.RUnlock()
	if connectionType != connectionTypeWSSRelay {
		t.Fatalf("initiator connection type = %q", connectionType)
	}
	responder.mu.RLock()
	connectionType = responder.connectionType
	responder.mu.RUnlock()
	if connectionType != connectionTypeWSSRelay {
		t.Fatalf("responder connection type = %q", connectionType)
	}

	if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	if err := responderSession.conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 4)
	if _, err := io.ReadFull(responderSession.conn, buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != "ping" {
		t.Fatalf("responder received %q", buf)
	}
	if _, err := responderSession.conn.Write([]byte("pong")); err != nil {
		t.Fatal(err)
	}
	if _, err := io.ReadFull(conn, buf); err != nil {
		t.Fatal(err)
	}
	if string(buf) != "pong" {
		t.Fatalf("initiator received %q", buf)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	waitForCondition(t, func() bool {
		select {
		case <-responderSession.conn.closed:
			return true
		default:
			return false
		}
	})
}
