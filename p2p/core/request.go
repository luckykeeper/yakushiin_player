package core

import (
	"fmt"
	"strings"

	"noaHandler/p2p/file"
)

type requestConnector interface {
	peersForMD5(string) []string
	directLink(string) *peerLink
	relayLink(string) *peerLink
	openRelay(string) (*peerLink, error)
}

func (m *Manager) peersForMD5(fileMD5 string) []string {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]string, 0)
	for _, peer := range m.peers {
		if peer.DeviceID == "" || peer.DeviceID == m.deviceID {
			continue
		}
		if contains(peer.MD5s, fileMD5) {
			out = append(out, peer.DeviceID)
		}
	}
	return out
}

func (m *Manager) directLink(peerID string) *peerLink {
	m.mu.RLock()
	defer m.mu.RUnlock()
	link := m.links[peerID]
	if link != nil && link.kind != connKindRelay {
		return link
	}
	return nil
}

func (m *Manager) relayLink(peerID string) *peerLink {
	m.mu.RLock()
	if link := m.links[peerID]; link != nil && link.kind == connKindRelay {
		m.mu.RUnlock()
		return link
	}
	if link := m.relayLinks[peerID]; link != nil {
		m.mu.RUnlock()
		return link
	}
	session := m.relayByPeer[peerID]
	registered := session != nil && m.relaySessions[session.id] == session
	m.mu.RUnlock()
	if session == nil || !session.initiator || !registered {
		return nil
	}
	select {
	case <-session.ready:
	default:
		return nil
	}
	select {
	case <-session.conn.closed:
		return nil
	default:
	}
	if err := session.result(); err != nil {
		return nil
	}
	return newPeerLink(peerID, connKindRelay, session.conn)
}

func (m *Manager) openRelay(peerID string) (*peerLink, error) {
	m.mu.RLock()
	self := m.deviceID
	existing := m.relayByPeer[peerID]
	m.mu.RUnlock()
	if self < peerID && existing == nil {
		return nil, fmt.Errorf("等待对端发起 relay 会话")
	}
	raw, err := m.RequestRelay(peerID)
	if err != nil {
		return nil, err
	}
	link := newPeerLink(peerID, connKindRelay, raw)
	m.mu.Lock()
	m.relayLinks[peerID] = link
	m.mu.Unlock()
	return link, nil
}

func selectRequestLink(connector requestConnector, fileMD5 string) (*peerLink, error) {
	peers := connector.peersForMD5(fileMD5)
	if len(peers) == 0 {
		return nil, fmt.Errorf("没有peer提供该MD5")
	}
	// 文件只走直连/打洞链路；relay 会话仅用于信令协调，不承载文件数据。
	// 无直连 link 时返回错误，由业务层回落网关 HTTP 下载。
	for _, peerID := range peers {
		if link := connector.directLink(peerID); link != nil {
			return link, nil
		}
	}
	return nil, fmt.Errorf("没有可用的直连/打洞链路（peer数%d），请回落网关下载", len(peers))
}

func (m *Manager) RequestFile(fileMD5, destDir string) (string, error) {
	fileMD5 = strings.ToLower(strings.TrimSpace(fileMD5))
	if !isMD5(fileMD5) {
		return "", fmt.Errorf("文件 MD5 格式无效")
	}
	link, err := selectRequestLink(m, fileMD5)
	if err != nil {
		return "", err
	}
	m.mu.RLock()
	svc := m.fileSvc
	m.mu.RUnlock()
	if svc == nil {
		return "", fmt.Errorf("文件服务未初始化")
	}
	m.mu.Lock()
	m.lastRequestKind = kindString(link.kind)
	m.mu.Unlock()
	// UDP 打洞链路底层是数据报，分块必须小；TCP/QUIC/relay 是流，用大块减少往返。
	chunkSize := file.StreamChunkSize
	if link.kind == connKindUDPPunch {
		chunkSize = file.ChunkSize
	}
	path, err := svc.Request(link.framed, fileMD5, destDir, chunkSize)
	if err != nil {
		if link.kind != connKindRelay {
			m.dropLink(link)
		}
		return "", err
	}
	return path, nil
}

var _ requestConnector = (*Manager)(nil)
var _ peerConnector = (*managerConnector)(nil)
