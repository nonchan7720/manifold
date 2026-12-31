package mcpsrv

import "encoding/json"

// EdgeFrameType is the "type" discriminator of an edge WebSocket envelope
// frame (see the "フレーム定義" table in docs/design/webmcp-reverse-gateway_ja.md).
type EdgeFrameType string

const (
	EdgeFrameAuth    EdgeFrameType = "auth"
	EdgeFrameReady   EdgeFrameType = "ready"
	EdgeFrameAppUp   EdgeFrameType = "app.up"
	EdgeFrameAppDown EdgeFrameType = "app.down"
	EdgeFrameMCP     EdgeFrameType = "mcp"
	EdgeFramePing    EdgeFrameType = "ping"
	EdgeFramePong    EdgeFrameType = "pong"
	EdgeFrameError   EdgeFrameType = "error"

	// デバイス上のアプリ（provider: device）が使うフレーム（docs/device-tools_ja.md）。
	EdgeFrameDeviceUp    EdgeFrameType = "device.up"
	EdgeFrameDeviceDown  EdgeFrameType = "device.down"
	EdgeFrameDeviceState EdgeFrameType = "device.state"
)

// EdgeDeviceServer は、ready フレームで伝える、デバイスのツールを公開するサーバー。
type EdgeDeviceServer struct {
	Name string `json:"name"`
	// Packs は公開を許可するパック。省略はすべて許可。
	Packs []string `json:"packs,omitempty"`
}

// EdgeEnvelope is the single frame shape multiplexed over the edge
// WebSocket connection. Fields are populated according to Type; unused
// fields are omitted on the wire.
type EdgeEnvelope struct {
	V            int             `json:"v,omitempty"`
	Type         EdgeFrameType   `json:"type"`
	Token        string          `json:"token,omitempty"`
	HeartbeatSec int             `json:"heartbeatSec,omitempty"`
	Origins      []string        `json:"origins,omitempty"`
	Origin       string          `json:"origin,omitempty"`
	AppSession   string          `json:"appSession,omitempty"`
	Payload      json.RawMessage `json:"payload,omitempty"`
	Message      string          `json:"message,omitempty"`

	// 以下はデバイス用。Device / Packs / State はプラットフォームごとに項目が増えうるので、
	// ここでは解釈しない（型の違う項目が 1 つあるだけで接続が切れるのを避ける。
	// NewEdgeDevice が使う項目だけを読む）。
	DeviceID string             `json:"deviceId,omitempty"`
	Servers  []EdgeDeviceServer `json:"servers,omitempty"`
	Device   json.RawMessage    `json:"device,omitempty"`
	Packs    json.RawMessage    `json:"packs,omitempty"`
	State    json.RawMessage    `json:"state,omitempty"`
}
