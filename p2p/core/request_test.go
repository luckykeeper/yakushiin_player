package core

import (
	"errors"
	"net"
	"strings"
	"testing"
)

type fakeRequestConnector struct {
	peers     map[string][]string
	direct    map[string]*peerLink
	relay     map[string]*peerLink
	openErr   error
	openCalls []string
	links     []*peerLink
}

func newFakeRequestConnector() *fakeRequestConnector {
	return &fakeRequestConnector{
		peers:  map[string][]string{},
		direct: map[string]*peerLink{},
		relay:  map[string]*peerLink{},
	}
}

func (f *fakeRequestConnector) newLink(id string, kind connKind) *peerLink {
	left, _ := net.Pipe()
	link := newPeerLink(id, kind, left)
	f.links = append(f.links, link)
	return link
}

func (f *fakeRequestConnector) closeAll() {
	for _, link := range f.links {
		_ = link.Close()
	}
}

func (f *fakeRequestConnector) peersForMD5(fileMD5 string) []string {
	return f.peers[fileMD5]
}

func (f *fakeRequestConnector) directLink(peerID string) *peerLink {
	return f.direct[peerID]
}

func (f *fakeRequestConnector) relayLink(peerID string) *peerLink {
	return f.relay[peerID]
}

func (f *fakeRequestConnector) openRelay(peerID string) (*peerLink, error) {
	f.openCalls = append(f.openCalls, peerID)
	if f.openErr != nil {
		return nil, f.openErr
	}
	return f.newLink(peerID, connKindRelay), nil
}

func TestSelectRequestLinkPrefersDirect(t *testing.T) {
	connector := newFakeRequestConnector()
	defer connector.closeAll()
	connector.peers["md5"] = []string{"a", "b"}
	connector.relay["a"] = connector.newLink("a", connKindRelay)
	direct := connector.newLink("b", connKindTCPLAN)
	connector.direct["b"] = direct
	link, err := selectRequestLink(connector, "md5")
	if err != nil {
		t.Fatal(err)
	}
	if link != direct {
		t.Fatal("did not select direct link")
	}
	if len(connector.openCalls) != 0 {
		t.Fatalf("openRelay called: %v", connector.openCalls)
	}
}

func TestSelectRequestLinkNeverUsesRelay(t *testing.T) {
	connector := newFakeRequestConnector()
	defer connector.closeAll()
	connector.peers["md5"] = []string{"b"}
	relay := connector.newLink("b", connKindRelay)
	connector.relay["b"] = relay
	_, err := selectRequestLink(connector, "md5")
	if err == nil {
		t.Fatal("relay must not be used for file transfer")
	}
	if len(connector.openCalls) != 0 {
		t.Fatalf("openRelay called: %v", connector.openCalls)
	}
}

func TestSelectRequestLinkNoDirectFallsBackToGateway(t *testing.T) {
	connector := newFakeRequestConnector()
	defer connector.closeAll()
	connector.peers["md5"] = []string{"a"}
	_, err := selectRequestLink(connector, "md5")
	if err == nil || !strings.Contains(err.Error(), "回落网关") {
		t.Fatalf("err = %v, want gateway fallback hint", err)
	}
	if len(connector.openCalls) != 0 {
		t.Fatalf("openRelay called: %v", connector.openCalls)
	}
}

func TestSelectRequestLinkNoPeer(t *testing.T) {
	connector := newFakeRequestConnector()
	defer connector.closeAll()
	_, err := selectRequestLink(connector, "md5")
	if err == nil || !strings.Contains(err.Error(), "没有peer提供该MD5") {
		t.Fatalf("err = %v", err)
	}
}

func TestSelectRequestLinkRelayFailureIsExplicit(t *testing.T) {
	connector := newFakeRequestConnector()
	defer connector.closeAll()
	connector.peers["md5"] = []string{"a"}
	connector.openErr = errors.New("relay denied")
	_, err := selectRequestLink(connector, "md5")
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "回落网关") {
		t.Fatalf("err = %v", err)
	}
	if len(connector.openCalls) != 0 {
		t.Fatalf("openRelay called: %v", connector.openCalls)
	}
}

func TestRequestFileRejectsInvalidMD5(t *testing.T) {
	m := NewManager()
	if _, err := m.RequestFile("not-a-md5", t.TempDir()); err == nil {
		t.Fatal("expected invalid md5 error")
	}
}
