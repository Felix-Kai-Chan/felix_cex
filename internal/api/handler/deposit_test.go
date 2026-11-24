package handler

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"cex-backend/internal/api/middleware"
	"cex-backend/internal/money"
	"cex-backend/internal/persistence"

	"github.com/gin-gonic/gin"
)

type fakeDepositLister struct {
	rows      []persistence.ChainDepositModel
	total     int64
	userID    string
	gotLimit  int
	gotOffset int
	listErr   error
	countErr  error
}

func (f *fakeDepositLister) ListByUserPage(userID string, limit, offset int) ([]persistence.ChainDepositModel, error) {
	f.userID = userID
	f.gotLimit = limit
	f.gotOffset = offset
	return f.rows, f.listErr
}

func (f *fakeDepositLister) CountByUser(userID string) (int64, error) {
	if f.userID == "" {
		f.userID = userID
	}
	return f.total, f.countErr
}

func depositTestContext(method, target, userID string) (*gin.Context, *httptest.ResponseRecorder) {
	recorder := httptest.NewRecorder()
	context, _ := gin.CreateTestContext(recorder)
	context.Request = httptest.NewRequest(method, target, strings.NewReader(""))
	if userID != "" {
		context.Set(middleware.ContextUserIDKey, userID)
	}
	return context, recorder
}

func testDepositRow(userID string) persistence.ChainDepositModel {
	now := time.Date(2026, 6, 16, 12, 0, 0, 0, time.UTC)
	return persistence.ChainDepositModel{
		ID:             "dep_api_1",
		EventID:        "chain:deposit:11155111:0xabc",
		UserID:         &userID,
		ChainID:        11155111,
		Asset:          money.AssetETH,
		TxHash:         "0xabc",
		RawAmountWei:   "1000000000000000000",
		InternalAmount: persistence.Units(100000000),
		Status:         persistence.DepositCredited,
		Confirmations:  12,
		BlockNumber:    100,
		CreatedAt:      now,
		UpdatedAt:      now,
	}
}

func TestDepositListRequiresAuthentication(t *testing.T) {
	fake := &fakeDepositLister{}
	handler := NewDepositHandler(fake)
	context, recorder := depositTestContext(http.MethodGet, "/api/v1/me/deposits", "")

	handler.List(context)
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("未登录期望 401，实际 %d", recorder.Code)
	}
	if fake.userID != "" {
		t.Fatal("未认证请求不应访问仓储")
	}
}

func TestDepositListUsesTokenUserAndPagination(t *testing.T) {
	fake := &fakeDepositLister{rows: []persistence.ChainDepositModel{testDepositRow("user-alice")}, total: 21}
	handler := NewDepositHandler(fake)
	context, recorder := depositTestContext(http.MethodGet, "/api/v1/me/deposits?page=2&limit=10", "user-alice")

	handler.List(context)
	if recorder.Code != http.StatusOK {
		t.Fatalf("查询期望 200，实际 %d body=%s", recorder.Code, recorder.Body.String())
	}
	if fake.userID != "user-alice" || fake.gotLimit != 10 || fake.gotOffset != 10 {
		t.Fatalf("查询参数错误: user=%q limit=%d offset=%d", fake.userID, fake.gotLimit, fake.gotOffset)
	}
	body := recorder.Body.String()
	for _, expected := range []string{`"page":2`, `"limit":10`, `"total":21`, `"amount":"1"`, `"status":"CREDITED"`} {
		if !strings.Contains(body, expected) {
			t.Fatalf("响应缺少 %s: %s", expected, body)
		}
	}
	if strings.Contains(body, "user-bob") {
		t.Fatal("响应不应包含其他用户")
	}
}

func TestDepositListRejectsInvalidPagination(t *testing.T) {
	for _, query := range []string{"?page=0", "?page=nope", "?limit=0", "?limit=101", "?limit=nope"} {
		t.Run(query, func(t *testing.T) {
			fake := &fakeDepositLister{}
			handler := NewDepositHandler(fake)
			context, recorder := depositTestContext(http.MethodGet, "/api/v1/me/deposits"+query, "user-alice")
			handler.List(context)
			if recorder.Code != http.StatusBadRequest {
				t.Fatalf("非法分页 %s 期望 400，实际 %d", query, recorder.Code)
			}
			if fake.userID != "" {
				t.Fatal("非法分页不应访问仓储")
			}
		})
	}
}

func TestDepositListDefaultsAndEmptyList(t *testing.T) {
	fake := &fakeDepositLister{rows: []persistence.ChainDepositModel{}, total: 0}
	handler := NewDepositHandler(fake)
	context, recorder := depositTestContext(http.MethodGet, "/api/v1/me/deposits", "user-alice")
	handler.List(context)
	if recorder.Code != http.StatusOK {
		t.Fatalf("空列表期望 200，实际 %d", recorder.Code)
	}
	if fake.gotLimit != depositDefaultPageSize || fake.gotOffset != 0 {
		t.Fatalf("默认分页错误: limit=%d offset=%d", fake.gotLimit, fake.gotOffset)
	}
	if !strings.Contains(recorder.Body.String(), `"items":[]`) {
		t.Fatalf("空列表应返回 items=[]，实际 %s", recorder.Body.String())
	}
}

func TestFormatAssetAmountETH(t *testing.T) {
	amount, err := formatAssetAmount(money.AssetETH, 100000000)
	if err != nil || amount != "1" {
		t.Fatalf("ETH 金额格式化错误: %q, %v", amount, err)
	}
	if _, err := formatAssetAmount("UNKNOWN", 1); err == nil {
		t.Fatal("未知资产应格式化失败")
	}
}
