package handler_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cex-backend/internal/api/handler"
	"cex-backend/internal/api/middleware"
	"cex-backend/internal/websocket"

	"github.com/gin-gonic/gin"
	gorillaWS "github.com/gorilla/websocket"
)

var wsTestSecret = []byte("trade-ws-test-secret")

func newWSServer(t *testing.T, hub *websocket.Hub, secret []byte, allowedOrigins []string) *httptest.Server {
	t.Helper()

	gin.SetMode(gin.TestMode)
	h := handler.NewTradeWSHandler(hub, secret, gorillaWS.Upgrader{
		CheckOrigin: websocket.NewOriginChecker(allowedOrigins),
	})
	router := gin.New()
	router.GET("/ws", h.Handle)

	srv := httptest.NewServer(router)
	t.Cleanup(srv.Close)
	return srv
}

func newTestHub(t *testing.T) *websocket.Hub {
	t.Helper()
	hub := websocket.NewHub()
	go hub.Run()
	return hub
}

func wsURL(srv *httptest.Server) string {
	return strings.Replace(srv.URL, "http://", "ws://", 1) + "/ws"
}

func dialWS(t *testing.T, srv *httptest.Server, query string) (*gorillaWS.Conn, *http.Response, error) {
	t.Helper()
	url := wsURL(srv)
	if query != "" {
		url += "?" + query
	}
	return gorillaWS.DefaultDialer.Dial(url, nil)
}

func mustToken(t *testing.T, userID string) string {
	t.Helper()
	token, _, err := middleware.SignToken(wsTestSecret, userID, time.Hour, time.Now())
	if err != nil {
		t.Fatalf("SignToken: %v", err)
	}
	return token
}

// readEnvelope 读取一条下行消息（带超时）。
func readEnvelope(t *testing.T, conn *gorillaWS.Conn, wait time.Duration) (map[string]interface{}, bool) {
	t.Helper()
	if err := conn.SetReadDeadline(time.Now().Add(wait)); err != nil {
		t.Fatalf("SetReadDeadline: %v", err)
	}
	_, raw, err := conn.ReadMessage()
	if err != nil {
		return nil, false
	}
	var msg map[string]interface{}
	if err := json.Unmarshal(raw, &msg); err != nil {
		t.Fatalf("解析下行消息失败: %v", err)
	}
	return msg, true
}

func requireHTTPStatus(t *testing.T, resp *http.Response, want int) {
	t.Helper()
	if resp == nil {
		t.Fatalf("期望 HTTP %d，但未收到响应", want)
	}
	if resp.StatusCode != want {
		t.Fatalf("期望 HTTP %d，实际 %d", want, resp.StatusCode)
	}
}

// ===== 认证：必须在 Upgrade 之前拒绝 =====

func TestTradeWSRejectsMissingToken(t *testing.T) {
	srv := newWSServer(t, newTestHub(t), wsTestSecret, nil)

	resp, err := http.Get(srv.URL + "/ws")
	if err != nil {
		t.Fatalf("请求失败: %v", err)
	}
	defer resp.Body.Close()
	requireHTTPStatus(t, resp, http.StatusUnauthorized)

	if _, dialResp, dialErr := dialWS(t, srv, ""); dialErr == nil {
		t.Fatal("缺少 token 不应完成 WebSocket 升级")
	} else {
		requireHTTPStatus(t, dialResp, http.StatusUnauthorized)
	}
}

func TestTradeWSRejectsInvalidToken(t *testing.T) {
	srv := newWSServer(t, newTestHub(t), wsTestSecret, nil)

	if _, resp, err := dialWS(t, srv, "token=not-a-valid-token"); err == nil {
		t.Fatal("非法 token 不应完成 WebSocket 升级")
	} else {
		requireHTTPStatus(t, resp, http.StatusUnauthorized)
	}
}

func TestTradeWSRejectsTokenSignedWithOtherSecret(t *testing.T) {
	srv := newWSServer(t, newTestHub(t), wsTestSecret, nil)

	token, _, err := middleware.SignToken([]byte("another-secret"), "alice", time.Hour, time.Now())
	if err != nil {
		t.Fatalf("SignToken: %v", err)
	}
	if _, resp, err := dialWS(t, srv, "token="+token); err == nil {
		t.Fatal("跨密钥 token 不应完成 WebSocket 升级")
	} else {
		requireHTTPStatus(t, resp, http.StatusUnauthorized)
	}
}

func TestTradeWSRejectsExpiredToken(t *testing.T) {
	srv := newWSServer(t, newTestHub(t), wsTestSecret, nil)

	expired, _, err := middleware.SignToken(wsTestSecret, "alice", time.Minute, time.Now().Add(-2*time.Minute))
	if err != nil {
		t.Fatalf("SignToken: %v", err)
	}
	if _, resp, err := dialWS(t, srv, "token="+expired); err == nil {
		t.Fatal("过期 token 不应完成 WebSocket 升级")
	} else {
		requireHTTPStatus(t, resp, http.StatusUnauthorized)
	}
}

func TestTradeWSRejectsWhenSecretMissing(t *testing.T) {
	srv := newWSServer(t, newTestHub(t), nil, nil)

	token, _, err := middleware.SignToken(wsTestSecret, "alice", time.Hour, time.Now())
	if err != nil {
		t.Fatalf("SignToken: %v", err)
	}
	if _, resp, err := dialWS(t, srv, "token="+token); err == nil {
		t.Fatal("密钥缺失时必须 fail closed，不应完成升级")
	} else {
		requireHTTPStatus(t, resp, http.StatusUnauthorized)
	}
}

// ===== 身份隔离：user_id 参数被忽略；私有事件只投递给 OwnerID =====

func TestTradeWSIgnoresUserIDParamAndIsolatesPrivateEvents(t *testing.T) {
	hub := newTestHub(t)
	srv := newWSServer(t, hub, wsTestSecret, nil)

	// alice 的 token，但显式尝试 user_id=bob 伪装。
	conn, _, err := dialWS(t, srv, "token="+mustToken(t, "alice")+"&user_id=bob")
	if err != nil {
		t.Fatalf("合法 token 应能建立连接: %v", err)
	}
	defer conn.Close()

	// 等待注册与补发协程完成。
	time.Sleep(250 * time.Millisecond)

	// 先推送属于 bob 的私有事件：alice 的连接不应收到。
	hub.BroadcastToUser("bob", map[string]interface{}{"order_id": "o-bob", "status": "CANCELED"})
	// 再推送属于 alice 的事件。
	hub.BroadcastToUser("alice", map[string]interface{}{"order_id": "o-alice", "status": "CANCELED"})

	msg, ok := readEnvelope(t, conn, 2*time.Second)
	if !ok {
		t.Fatal("alice 应收到自己的撤单事件")
	}
	data, _ := msg["data"].(map[string]interface{})
	if data == nil || data["order_id"] != "o-alice" {
		t.Fatalf("alice 不应收到他人事件，实际收到: %v", msg)
	}

	if extra, ok := readEnvelope(t, conn, 300*time.Millisecond); ok {
		t.Fatalf("不应再收到其他事件，实际: %v", extra)
	}
}

func TestTradeWSGTDExpiryDeliveredOnlyToOwner(t *testing.T) {
	hub := newTestHub(t)
	srv := newWSServer(t, hub, wsTestSecret, nil)

	owner, _, err := dialWS(t, srv, "token="+mustToken(t, "gtd-owner"))
	if err != nil {
		t.Fatalf("owner 连接失败: %v", err)
	}
	defer owner.Close()

	other, _, err := dialWS(t, srv, "token="+mustToken(t, "gtd-other"))
	if err != nil {
		t.Fatalf("other 连接失败: %v", err)
	}
	defer other.Close()

	time.Sleep(250 * time.Millisecond)

	hub.BroadcastToUser("gtd-owner", map[string]interface{}{"order_id": "o-gtd", "status": "EXPIRED"})

	msg, ok := readEnvelope(t, owner, 2*time.Second)
	if !ok {
		t.Fatal("订单归属用户应收到 GTD 到期事件")
	}
	data, _ := msg["data"].(map[string]interface{})
	if data == nil || data["order_id"] != "o-gtd" {
		t.Fatalf("GTD 事件内容不符: %v", msg)
	}

	if extra, ok := readEnvelope(t, other, 300*time.Millisecond); ok {
		t.Fatalf("其他用户不得收到 GTD 到期事件，实际: %v", extra)
	}
}

func TestTradeWSPublicTradeBroadcastStaysGlobal(t *testing.T) {
	hub := newTestHub(t)
	srv := newWSServer(t, hub, wsTestSecret, nil)

	a, _, err := dialWS(t, srv, "token="+mustToken(t, "pub-a"))
	if err != nil {
		t.Fatalf("A 连接失败: %v", err)
	}
	defer a.Close()
	b, _, err := dialWS(t, srv, "token="+mustToken(t, "pub-b"))
	if err != nil {
		t.Fatalf("B 连接失败: %v", err)
	}
	defer b.Close()

	time.Sleep(250 * time.Millisecond)

	hub.BroadcastTrade([]map[string]int64{{"price": 100, "quantity": 1}})

	for name, conn := range map[string]*gorillaWS.Conn{"A": a, "B": b} {
		msg, ok := readEnvelope(t, conn, 2*time.Second)
		if !ok {
			t.Fatalf("%s 应收到公共成交事件", name)
		}
		if msg["type"] != string(websocket.TypeTrade) {
			t.Fatalf("%s 收到非成交消息: %v", name, msg)
		}
	}
}

// ===== Origin 白名单：不能替代 Token，但必须生效 =====

func TestTradeWSOriginAllowlist(t *testing.T) {
	hub := newTestHub(t)
	srv := newWSServer(t, hub, wsTestSecret, []string{"http://allowed.test"})
	token := mustToken(t, "alice")

	dialWithOrigin := func(origin string) (*gorillaWS.Conn, *http.Response, error) {
		header := http.Header{}
		if origin != "" {
			header.Set("Origin", origin)
		}
		return gorillaWS.DefaultDialer.Dial(wsURL(srv)+"?token="+token, header)
	}

	// 不在白名单：拒绝
	if conn, resp, err := dialWithOrigin("http://evil.test"); err == nil {
		conn.Close()
		t.Fatal("非白名单 Origin 不应完成升级")
	} else {
		requireHTTPStatus(t, resp, http.StatusForbidden)
	}

	// 命中白名单：放行
	conn, _, err := dialWithOrigin("http://allowed.test")
	if err != nil {
		t.Fatalf("白名单 Origin 应允许连接: %v", err)
	}
	conn.Close()
}
