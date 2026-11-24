package websocket

import (
	"encoding/json"
	"sync"
	"testing"
	"time"
)

func newRunningHub(t *testing.T) *Hub {
	t.Helper()
	h := NewHub()
	go h.Run()
	return h
}

// registerDirect 直接把客户端放进 Hub 成员表（不启动 Run），用于只验证补发逻辑的用例。
func registerDirect(h *Hub, c *Client) {
	h.mu.Lock()
	h.clients[c] = true
	h.mu.Unlock()
}

func newTestClient(userID string) *Client {
	return &Client{UserID: userID, Send: make(chan []byte, 64)}
}

func registerClient(t *testing.T, h *Hub, c *Client) {
	t.Helper()
	h.Register <- c
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		h.mu.RLock()
		_, ok := h.clients[c]
		h.mu.RUnlock()
		if ok {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("client %s 未完成注册", c.UserID)
}

func unregisterClient(t *testing.T, h *Hub, c *Client) {
	t.Helper()
	h.Unregister <- c
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		h.mu.RLock()
		_, ok := h.clients[c]
		h.mu.RUnlock()
		if !ok {
			return
		}
		time.Sleep(time.Millisecond)
	}
}

// drain 清空下行缓冲，避免补发线程（注册后 100ms）干扰断言。
func drain(c *Client) {
	for {
		select {
		case <-c.Send:
		default:
			return
		}
	}
}

// settleReplay 等待注册后的补发协程执行完（其内部 sleep 100ms），再清空缓冲。
func settleReplay(c *Client) {
	time.Sleep(150 * time.Millisecond)
	drain(c)
}

func recvWithin(c *Client, wait time.Duration) ([]byte, bool) {
	select {
	case msg := <-c.Send:
		return msg, true
	case <-time.After(wait):
		return nil, false
	}
}

func noMessageWithin(c *Client, wait time.Duration) bool {
	select {
	case msg := <-c.Send:
		_ = msg
		return false
	case <-time.After(wait):
		return true
	}
}

func TestBroadcastTradeIsPublicAndReachesAllClients(t *testing.T) {
	h := newRunningHub(t)
	alice := newTestClient("alice")
	bob := newTestClient("bob")
	registerClient(t, h, alice)
	registerClient(t, h, bob)
	settleReplay(alice)
	settleReplay(bob)

	h.BroadcastTrade([]map[string]int64{{"price": 100, "quantity": 2}})

	for _, c := range []*Client{alice, bob} {
		raw, ok := recvWithin(c, time.Second)
		if !ok {
			t.Fatalf("公共成交事件应对所有连接可见: user=%s", c.UserID)
		}
		var wire map[string]interface{}
		if err := json.Unmarshal(raw, &wire); err != nil {
			t.Fatalf("解析下行消息失败: %v", err)
		}
		if wire["type"] != string(TypeTrade) {
			t.Fatalf("消息类型期望 trade, 实际 %v", wire["type"])
		}
		// 下发的报文不得包含归属字段。
		if _, exists := wire["owner_id"]; exists {
			t.Fatal("下行报文不应包含 owner_id")
		}
		if _, exists := wire["user_id"]; exists {
			t.Fatal("下行报文不应包含 user_id")
		}
	}
}

func TestBroadcastToUserOnlyDeliversToOwner(t *testing.T) {
	h := newRunningHub(t)
	alice := newTestClient("alice")
	bob := newTestClient("bob")
	registerClient(t, h, alice)
	registerClient(t, h, bob)
	settleReplay(alice)
	settleReplay(bob)

	h.BroadcastToUser("alice", map[string]interface{}{"order_id": "o-alice", "status": "CANCELED"})

	raw, ok := recvWithin(alice, time.Second)
	if !ok {
		t.Fatal("订单归属用户应收到自己的撤单事件")
	}
	var wire map[string]interface{}
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatalf("解析下行消息失败: %v", err)
	}
	if wire["type"] != string(TypeOrder) {
		t.Fatalf("消息类型期望 order, 实际 %v", wire["type"])
	}

	if !noMessageWithin(bob, 300*time.Millisecond) {
		t.Fatal("其他用户不得收到该撤单事件")
	}
}

func TestBroadcastToUserDropsEventWithoutOwner(t *testing.T) {
	h := newRunningHub(t)
	alice := newTestClient("alice")
	registerClient(t, h, alice)
	settleReplay(alice)

	h.BroadcastToUser("", map[string]interface{}{"order_id": "o-x"})

	if !noMessageWithin(alice, 300*time.Millisecond) {
		t.Fatal("没有 OwnerID 的私有事件必须丢弃，不能退化为广播")
	}
	h.historyMu.RLock()
	historyLen := len(h.history)
	h.historyMu.RUnlock()
	if historyLen != 0 {
		t.Fatalf("被丢弃的事件不应进入历史缓冲, 实际 %d", historyLen)
	}
}

func TestReplayOnlyDeliversPrivateEventsToOwner(t *testing.T) {
	h := NewHub() // 不启动 Run：只验证补发归属逻辑

	now := time.Now().UnixMilli()
	h.pushHistory(Message{Type: TypeOrder, Data: map[string]interface{}{"order_id": "o-alice"}, Timestamp: now, OwnerID: "alice"})
	h.pushHistory(Message{Type: TypeOrder, Data: map[string]interface{}{"order_id": "o-bob"}, Timestamp: now, OwnerID: "bob"})
	h.pushHistory(Message{Type: TypeTrade, Data: []interface{}{map[string]interface{}{"price": 1, "quantity": 1}}, Timestamp: now})

	alice := newTestClient("alice")
	registerDirect(h, alice)
	h.ReplayForClient(alice)

	got := make([]map[string]interface{}, 0, 2)
	for i := 0; i < 2; i++ {
		raw, ok := recvWithin(alice, time.Second)
		if !ok {
			t.Fatalf("alice 应收到 2 条消息，实际只收到 %d 条", i)
		}
		var wire map[string]interface{}
		if err := json.Unmarshal(raw, &wire); err != nil {
			t.Fatalf("解析下行消息失败: %v", err)
		}
		got = append(got, wire)
	}

	if !noMessageWithin(alice, 200*time.Millisecond) {
		t.Fatal("alice 不应收到 bob 的私有事件")
	}

	var sawAliceOrder, sawPublicTrade bool
	for _, wire := range got {
		if wire["type"] == string(TypeOrder) {
			data := wire["data"].(map[string]interface{})
			if data["order_id"] == "o-alice" {
				sawAliceOrder = true
			}
			if data["order_id"] == "o-bob" {
				t.Fatal("补发把 bob 的私有事件发给了 alice")
			}
		}
		if wire["type"] == string(TypeTrade) {
			sawPublicTrade = true
		}
	}
	if !sawAliceOrder {
		t.Fatal("alice 应收到自己的私有事件")
	}
	if !sawPublicTrade {
		t.Fatal("公共成交事件应按原规则补发")
	}
}

// 回归用例：归属只看显式 OwnerID，不再通过 payload 里的 user_id 猜测。
func TestReplayIgnoresPayloadUserIDFields(t *testing.T) {
	h := NewHub()
	now := time.Now().UnixMilli()

	// 私有事件 OwnerID=bob，但 payload 伪造 user_id=alice。
	h.pushHistory(Message{
		Type:      TypeOrder,
		Data:      map[string]interface{}{"order_id": "o-bob", "user_id": "alice"},
		Timestamp: now,
		OwnerID:   "bob",
	})

	alice := newTestClient("alice")
	registerDirect(h, alice)
	h.ReplayForClient(alice)
	if !noMessageWithin(alice, 300*time.Millisecond) {
		t.Fatal("payload 中的 user_id 不应影响归属判定")
	}

	bob := newTestClient("bob")
	registerDirect(h, bob)
	h.ReplayForClient(bob)
	if _, ok := recvWithin(bob, time.Second); !ok {
		t.Fatal("OwnerID 对应的用户应收到私有事件")
	}
}

func TestReplayRespectsTimeWindow(t *testing.T) {
	h := NewHub()
	old := time.Now().Add(-2 * replayWindow).UnixMilli()
	h.pushHistory(Message{Type: TypeOrder, Data: map[string]interface{}{"order_id": "o-old"}, Timestamp: old, OwnerID: "alice"})

	alice := newTestClient("alice")
	registerDirect(h, alice)
	h.ReplayForClient(alice)
	if !noMessageWithin(alice, 300*time.Millisecond) {
		t.Fatal("超出 60 秒窗口的历史消息不应补发")
	}
}

// 并发场景：注册 / 断开 / 公共广播 / 定向广播同时进行，用于 -race 检测。
func TestHubConcurrentRegisterUnregisterBroadcast(t *testing.T) {
	h := newRunningHub(t)

	var wg sync.WaitGroup
	stop := make(chan struct{})

	// 持续公共广播
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				h.BroadcastTrade([]map[string]int64{{"price": 1, "quantity": 1}})
			}
		}
	}()

	// 持续定向广播
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				h.BroadcastToUser("owner-1", map[string]interface{}{"order_id": "o"})
			}
		}
	}()

	const workers = 8
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			userID := "owner-1"
			if idx%2 == 0 {
				userID = "owner-2"
			}
			c := newTestClient(userID)
			h.Register <- c

			// 消费下行，避免慢客户端被摘除
			go func() {
				for {
					select {
					case _, ok := <-c.Send:
						if !ok {
							return
						}
					case <-stop:
						return
					}
				}
			}()

			time.Sleep(20 * time.Millisecond)
			h.Unregister <- c
		}(i)
	}

	time.Sleep(300 * time.Millisecond)
	close(stop)
	wg.Wait()
}
