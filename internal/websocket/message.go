package websocket

import "encoding/json"

// MessageType 消息类型
type MessageType string

const (
	TypeTrade MessageType = "trade" // 成交推送（公共市场数据）
	TypeOrder MessageType = "order" // 订单状态更新（私有，必须携带 OwnerID）
	TypeDepth MessageType = "depth" // 深度更新
	TypePong  MessageType = "pong"  // 心跳响应
)

// Message WebSocket 消息结构
type Message struct {
	Type      MessageType `json:"type"`
	Data      interface{} `json:"data"`
	Timestamp int64       `json:"timestamp"`

	// OwnerID 是私有事件（订单状态等）的归属用户。
	// 为空表示公共事件（如内部成交行情），允许广播与补发给所有连接。
	// 该字段只用于服务端投递与补发判定，不下发给客户端（json:"-"）。
	OwnerID string `json:"-"`
}

// IsPrivate 报告该消息是否为私有事件。
func (m Message) IsPrivate() bool {
	return m.OwnerID != ""
}

// wireMessage 是实际下发给客户端的结构，刻意不包含 OwnerID。
type wireMessage struct {
	Type      MessageType `json:"type"`
	Data      interface{} `json:"data"`
	Timestamp int64       `json:"timestamp"`
}

// encodeForSend 序列化下发给客户端的内容（不含 OwnerID）。
func encodeForSend(msg Message) []byte {
	data, _ := json.Marshal(wireMessage{
		Type:      msg.Type,
		Data:      msg.Data,
		Timestamp: msg.Timestamp,
	})
	return data
}

// VisibleTo 报告该消息对指定用户是否可见：
// 公共事件所有人可见，私有事件仅归属用户可见。
func (m Message) VisibleTo(userID string) bool {
	if !m.IsPrivate() {
		return true
	}
	return m.OwnerID == userID
}
