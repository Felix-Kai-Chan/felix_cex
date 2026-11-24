package websocket

import (
	"log/slog"
	"sync"
	"time"
)

const (
	// HistorySize 消息历史缓冲区大小（保存最近 N 条消息）
	HistorySize = 1000
	// replayWindow 断线重连补发的时间窗口
	replayWindow = 60 * time.Second
)

// Hub 管理所有 WebSocket 连接
type Hub struct {
	clients    map[*Client]bool
	broadcast  chan []byte
	Register   chan *Client
	Unregister chan *Client
	mu         sync.RWMutex

	// 消息历史缓冲区（用于断线重连补发）
	history   []Message
	historyMu sync.RWMutex
}

// NewHub 创建 Hub
func NewHub() *Hub {
	return &Hub{
		clients:    make(map[*Client]bool),
		broadcast:  make(chan []byte),
		Register:   make(chan *Client),
		Unregister: make(chan *Client),
		history:    make([]Message, 0, HistorySize),
	}
}

// Run 启动 Hub
func (h *Hub) Run() {
	for {
		select {
		case client := <-h.Register:
			h.mu.Lock()
			h.clients[client] = true
			h.mu.Unlock()
			slog.Info("websocket client connected", "user_id", client.UserID)

			// 重连时补发历史消息
			go h.ReplayForClient(client)

		case client := <-h.Unregister:
			h.mu.Lock()
			if _, ok := h.clients[client]; ok {
				delete(h.clients, client)
				close(client.Send)
			}
			h.mu.Unlock()
			slog.Info("websocket client disconnected", "user_id", client.UserID)

		case message := <-h.broadcast:
			h.broadcastToAll(message)
		}
	}
}

// broadcastToAll 处理公共事件的全局投递。
//
// 并发约束：读锁期间只做"投递 + 收集慢客户端"，绝不在 RLock 下修改 clients map；
// 需要摘除慢客户端时再升级为写锁。这样避免 RLock 下并发写 map 的 data race。
func (h *Hub) broadcastToAll(message []byte) {
	var slow []*Client

	h.mu.RLock()
	for client := range h.clients {
		select {
		case client.Send <- message:
		default:
			slow = append(slow, client)
		}
	}
	h.mu.RUnlock()

	if len(slow) == 0 {
		return
	}

	h.mu.Lock()
	for _, client := range slow {
		if _, ok := h.clients[client]; !ok {
			continue
		}
		delete(h.clients, client)
		close(client.Send)
	}
	h.mu.Unlock()
}

// BroadcastTrade 广播内部成交行情（公共事件，允许全局广播）。
//
// 公共事件的 Data 不得包含订单归属等用户私有信息。
func (h *Hub) BroadcastTrade(tradeData interface{}) {
	h.BroadcastPublic(TypeTrade, tradeData)
}

// BroadcastPublic 广播一条公共事件：全局投递且允许向任意连接补发。
func (h *Hub) BroadcastPublic(msgType MessageType, data interface{}) {
	msg := Message{
		Type:      msgType,
		Data:      data,
		Timestamp: time.Now().UnixMilli(),
		OwnerID:   "",
	}
	h.pushHistory(msg)
	h.broadcast <- encodeForSend(msg)
}

// BroadcastToUser 只推送给指定用户（私有事件，如撤单、GTD 到期）。
//
// 私有事件不会进入全局 broadcast 通道，只有 OwnerID 对应的连接能收到；
// 补发（ReplayForClient）同样只按 OwnerID 匹配。
func (h *Hub) BroadcastToUser(userID string, orderData interface{}) {
	if userID == "" {
		// 没有归属用户的"私有事件"无法安全投递，直接丢弃而不是退化为全局广播。
		slog.Warn("dropping private websocket event without owner")
		return
	}

	msg := Message{
		Type:      TypeOrder,
		Data:      orderData,
		Timestamp: time.Now().UnixMilli(),
		OwnerID:   userID,
	}
	h.pushHistory(msg)
	data := encodeForSend(msg)

	h.mu.RLock()
	defer h.mu.RUnlock()
	for client := range h.clients {
		if client.UserID != userID {
			continue
		}
		select {
		case client.Send <- data:
		default:
			// 发送失败，跳过（慢客户端不阻塞其他连接）
		}
	}
}

// pushHistory 推送消息到历史缓冲区（保留 OwnerID 用于补发归属判定）
func (h *Hub) pushHistory(msg Message) {
	h.historyMu.Lock()
	defer h.historyMu.Unlock()

	h.history = append(h.history, msg)
	if len(h.history) > HistorySize {
		h.history = h.history[len(h.history)-HistorySize:]
	}
}

// ReplayForClient 客户端重连时补发历史消息。
//
// 归属判定只使用消息自带的显式 OwnerID：
//   - 公共事件（OwnerID 为空）对所有连接补发；
//   - 私有事件只补发给 OwnerID == client.UserID 的连接。
//
// 不再通过 user_id / buyer_id 等业务字段猜测归属，因此无法通过伪造 user_id
// 获取其他用户的历史消息。
func (h *Hub) ReplayForClient(client *Client) {
	// 等待客户端初始化完成
	time.Sleep(100 * time.Millisecond)

	// 关键并发约束：客户端可能在等待期间已断开（Send 已被关闭）。
	// 关闭动作都在 h.mu 写锁内完成，因此这里全程持有读锁并先校验成员关系，
	// 就不会出现向已关闭 channel 发送而 panic 的情况。
	h.mu.RLock()
	defer h.mu.RUnlock()

	if _, ok := h.clients[client]; !ok {
		return
	}

	h.historyMu.RLock()
	defer h.historyMu.RUnlock()

	cutoff := time.Now().Add(-replayWindow).UnixMilli()

	sentCount := 0
	for _, msg := range h.history {
		if msg.Timestamp < cutoff {
			continue
		}
		if !msg.VisibleTo(client.UserID) {
			continue
		}

		select {
		case client.Send <- encodeForSend(msg):
			sentCount++
		default:
			// 发送失败，跳过
		}
	}

	if sentCount > 0 {
		slog.Info("replayed history messages",
			"user_id", client.UserID,
			"count", sentCount,
		)
	}
}
