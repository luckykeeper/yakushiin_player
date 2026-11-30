package protocol

// WSS 信令消息类型（客户端与 noaHandler 共用）
const (
	TypeAuth            = "auth"
	TypeChallenge       = "challenge"
	TypeAuthOK          = "auth_ok"
	TypePeersQuery      = "peers_query"
	TypePeers           = "peers"
	TypeInventory       = "inventory"
	TypeInventoryAck    = "inventory_ack"
	TypePeerAddr        = "peer_addr"
	TypePeerAddrAck     = "peer_addr_ack"
	TypeRelayRequest    = "relay_request"
	TypeRelayInvite     = "relay_invite"
	TypeRelayJoin       = "relay_join"
	TypeRelayJoinAck    = "relay_join_ack"
	TypeRelayHello      = "relay_hello"
	TypeRelayHelloAck   = "relay_hello_ack"
	TypeHolePunch       = "holepunch"
	TypeHolePunchAck    = "holepunch_ack"
	TypeRelayData       = "relay_data"
	TypeSignalOffer     = "signal_offer"
	TypeSignalAnswer    = "signal_answer"
	TypeSignalCandidate = "signal_candidate"
	TypePing            = "ping"
	TypePong            = "pong"
	TypeError           = "error"
	// 网络变化时通知对端丢弃本端 stale link 并重新判断可达性
	TypeNetworkChanged = "network_changed"
)

// PeerInfo WSS 返回的可直连设备信息
type PeerInfo struct {
	DeviceID       string   `json:"deviceId"`
	Name           string   `json:"name"`
	PublicKey      string   `json:"publicKey,omitempty"`
	Addresses      []string `json:"addresses"`
	MD5s           []string `json:"md5s"`
	ConnectionType string   `json:"connectionType,omitempty"`
	NatType        string   `json:"natType,omitempty"`
}

// 直连文件协议消息类型（承载在 ICE 选出的 net.Conn 上）
const (
	TypeFileRequest   = "file_request"
	TypeFileResponse  = "file_response"
	TypeFileClose     = "file_close"
	TypeAuthChallenge = "auth_challenge"
	TypeAuthResponse  = "auth_response"
)

// AuthChallenge/AuthResponse 在 ICE 直连上做一次 token 派生的 HMAC 挑战，避免未授权连接读取文件
type AuthChallenge struct {
	Type  string `json:"type"`
	Nonce string `json:"nonce"`
}

type AuthResponse struct {
	Type     string `json:"type"`
	DeviceID string `json:"deviceId"`
	MAC      string `json:"mac"`
}

// FileRequest 请求某个 MD5 文件的指定区间
type FileRequest struct {
	Type      string `json:"type"`
	MD5       string `json:"md5"`
	Offset    int64  `json:"offset"`
	Length    int64  `json:"length"`
	SessionID string `json:"sessionId,omitempty"`
}

// FileResponse 文件响应头；实际字节在帧的 Payload 中
type FileResponse struct {
	Type       string `json:"type"`
	MD5        string `json:"md5"`
	Offset     int64  `json:"offset"`
	Length     int64  `json:"length"`
	TotalSize  int64  `json:"totalSize"`
	StatusCode int    `json:"statusCode"`
	Message    string `json:"message,omitempty"`
}

// SignalMessage 是 WSS 与 ICE 打洞的信令信封。
// 同一结构覆盖认证、设备列表、库存、offer/answer/candidate 等消息，便于跨语言映射。
type SignalMessage struct {
	Type           string         `json:"type"`
	From           string         `json:"from,omitempty"`
	To             string         `json:"to,omitempty"`
	Token          string         `json:"token,omitempty"`
	DeviceID       string         `json:"deviceId,omitempty"`
	Name           string         `json:"name,omitempty"`
	PublicKey      string         `json:"publicKey,omitempty"`
	Ephemeral      string         `json:"ephemeral,omitempty"`
	Data           map[string]any `json:"data,omitempty"`
	Nonce          string         `json:"nonce,omitempty"`
	Signature      string         `json:"signature,omitempty"`
	Addresses      []string       `json:"addresses,omitempty"`
	Peers          []PeerInfo     `json:"peers,omitempty"`
	MD5s           []string       `json:"md5s,omitempty"`
	ConnectionType string         `json:"connectionType,omitempty"`
	NatType        string         `json:"natType,omitempty"`
	SessionID      string         `json:"sessionId,omitempty"`
	Ufrag          string         `json:"ufrag,omitempty"`
	Pwd            string         `json:"pwd,omitempty"`
	Candidates     []string       `json:"candidates,omitempty"`
	Candidate      string         `json:"candidate,omitempty"`
	Message        string         `json:"message,omitempty"`
	StatusCode     int            `json:"statusCode,omitempty"`
	StatusText     string         `json:"statusText,omitempty"`
}
