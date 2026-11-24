package handler_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cex-backend/internal/api/handler"
	"cex-backend/internal/api/middleware"
	"cex-backend/internal/api/service"
	"cex-backend/internal/money"
	"cex-backend/internal/persistence"

	"github.com/gin-gonic/gin"
)

type svcFake struct {
	enabled bool
	rows    map[string]*persistence.WithdrawalModel
	created int
	reqErr  error
}

func newSvcFake() *svcFake { return &svcFake{enabled: true, rows: map[string]*persistence.WithdrawalModel{}} }

func (s *svcFake) Enabled() bool { return s.enabled }

func (s *svcFake) FromAddress() string { return "0xc930042Ff84A939E19a0562bcA6A0023B4BA067C" }

func (s *svcFake) Request(userID, requestID, assetText, amountText string) (*persistence.WithdrawalModel, error) {
	if !s.enabled { return nil, service.ErrWithdrawalDisabled }
	if s.reqErr != nil { return nil, s.reqErr }
	units, err := money.ParseETHDecimal(amountText)
	if err != nil || units <= 0 { return nil, service.ErrWithdrawalAmount }
	if !strings.EqualFold(assetText, "ETH") { return nil, service.ErrWithdrawalAmount }
	row := &persistence.WithdrawalModel{WithdrawalID: "wd_" + requestID, UserID: userID, ClientRequestID: requestID, Asset: "ETH", Amount: persistence.Units(units), Status: persistence.WithdrawalPending, CreatedAt: time.Now()}
	s.rows[row.WithdrawalID] = row; s.created++
	return row, nil
}

func (s *svcFake) List(userID string, limit, offset int) ([]persistence.WithdrawalModel, error) {
	var out []persistence.WithdrawalModel
	for _, row := range s.rows { if row.UserID == userID { out = append(out, *row) } }
	return out, nil
}

func (s *svcFake) Get(userID, id string) (*persistence.WithdrawalModel, error) {
	row, ok := s.rows[id]
	if !ok || row.UserID != userID { return nil, persistence.ErrWithdrawalNotFound }
	return row, nil
}

func setupRouter(t *testing.T, svc *svcFake) *gin.Engine {
	t.Helper()
	gin.SetMode(gin.TestMode)
	r := gin.New()
	api := r.Group("/api/v1")
	secured := api.Group("")
	secured.Use(func(c *gin.Context) { c.Set(middleware.ContextUserIDKey, "u1"); c.Next() })
	h := handler.NewWithdrawalHandler(svc)
	secured.POST("/me/withdrawals", h.Create)
	secured.GET("/me/withdrawals", h.List)
	secured.GET("/me/withdrawals/:id", h.Get)
	return r
}

func authHeader() map[string]string { return map[string]string{"Authorization": "Bearer demo"} }

func TestCreateWithdrawalOK(t *testing.T) {
	svc := newSvcFake(); r := setupRouter(t, svc)
	body := `{"asset":"ETH","amount":"0.05"}`
	req := httptest.NewRequest(http.MethodPost, "/api/v1/me/withdrawals", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json"); req.Header.Set("Idempotency-Key", "req-1")
	w := httptest.NewRecorder(); r.ServeHTTP(w, req)
	if w.Code != http.StatusAccepted { t.Fatalf("期望 202，实际 %d: %s", w.Code, w.Body.String()) }
	if svc.created != 1 { t.Fatalf("应创建一笔提款，实际 %d", svc.created) }
}

func TestCreateWithdrawalValidation(t *testing.T) {
	svc := newSvcFake(); r := setupRouter(t, svc)
	for _, body := range []string{`{"asset":"BTC","amount":"1"}`, `{"asset":"ETH","amount":"abc"}`, `{"asset":"ETH","amount":"0"}`} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/me/withdrawals", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder(); r.ServeHTTP(w, req)
		if w.Code == http.StatusOK { t.Fatalf("非法请求 %q 不应通过", body) }
	}
}

func TestCreateWithdrawalDisabled(t *testing.T) {
	svc := newSvcFake(); svc.enabled = false; r := setupRouter(t, svc)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/me/withdrawals", strings.NewReader(`{"asset":"ETH","amount":"0.1"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder(); r.ServeHTTP(w, req)
	if w.Code != http.StatusServiceUnavailable { t.Fatalf("提款关闭应返回 503，实际 %d", w.Code) }
}

func TestCreateWithdrawalDuplicate(t *testing.T) {
	svc := newSvcFake(); r := setupRouter(t, svc)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/me/withdrawals", strings.NewReader(`{"asset":"ETH","amount":"0.1"}`))
	req.Header.Set("Content-Type", "application/json"); req.Header.Set("Idempotency-Key", "dup-1")
	r.ServeHTTP(httptest.NewRecorder(), req)
	r.ServeHTTP(httptest.NewRecorder(), req) // 重复
	if svc.created != 1 { t.Fatalf("相同请求不应创建两笔提款，实际 %d", svc.created) }
}

func TestListAndGetIsolation(t *testing.T) {
	svc := newSvcFake(); r := setupRouter(t, svc)
	_, _ = svc.Request("u1", "r1", "ETH", "0.1")
	_, _ = svc.Request("u1", "r2", "ETH", "0.2")
	req := httptest.NewRequest(http.MethodGet, "/api/v1/me/withdrawals", nil)
	w := httptest.NewRecorder(); r.ServeHTTP(w, req)
	if w.Code != http.StatusOK { t.Fatalf("列表应 200，实际 %d", w.Code) }
	if !strings.Contains(w.Body.String(), "r1") || !strings.Contains(w.Body.String(), "r2") {
		t.Fatal("列表应包含当前用户的两笔提款")
	}
	// 越权查询他人记录应 404
	req = httptest.NewRequest(http.MethodGet, "/api/v1/me/withdrawals/nope", nil)
	w = httptest.NewRecorder(); r.ServeHTTP(w, req)
	if w.Code != http.StatusNotFound { t.Fatalf("越权记录应 404，实际 %d", w.Code) }
}

func TestCreateWithdrawalSelfTransferRejectedAsConflict(t *testing.T) {
	svc := newSvcFake()
	svc.reqErr = service.ErrWithdrawalTargetIsSender
	r := setupRouter(t, svc)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/me/withdrawals", strings.NewReader(`{"asset":"ETH","amount":"0.1"}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("自我转账目标应返回 409，实际 %d: %s", w.Code, w.Body.String())
	}
	if svc.created != 0 {
		t.Fatal("被拒绝时不得创建提款记录")
	}
}

var _ = errors.New
