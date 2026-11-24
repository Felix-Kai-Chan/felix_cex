package service

import (
	"encoding/json"
	"sort"
	"strconv"
	"strings"
	"time"

	"cex-backend/internal/money"
	"cex-backend/internal/persistence"
	"gorm.io/gorm"
)

// ReconcileStatus 对账状态。
type ReconcileStatus string

const (
	ReconcileStatusPass         = ReconcileStatus("PASS")
	ReconcileStatusMismatch     = ReconcileStatus("MISMATCH")
	ReconcileStatusUnverifiable = ReconcileStatus("UNVERIFIABLE")
	ReconcileStatusError        = ReconcileStatus("ERROR")
)

// AccountReconcileResult 单账户资产对账结果。
// 所有金额都是资产对应的 int64 定点单位，比较一律严格相等，不存在任何容差。
type AccountReconcileResult struct {
	UserID               string
	Asset                string
	Available            persistence.Units
	Frozen               persistence.Units
	Total                persistence.Units
	ExpectedFrozen       persistence.Units
	FrozenDifference     persistence.Units
	Status               ReconcileStatus
	Reason               string
	OpenOrderCount       int
	ContributingOrderIDs []string // 参与计算的订单（最多 20 条，用于定位异常）
	UnverifiableOrderIDs []string // 历史数据不足的订单（最多 20 条）
	TerminalUnsettledIDs []string // 订单已终态但资金未结算（最多 20 条）
	LegacyLedgerRows     int      // 缺少事件标识的历史流水行数（仅供参考，不影响结果）
}

// MarshalJSON 以资产精度输出十进制字符串。
// 运维 CLI 直接打印该结构，绝不能把内部定点单位当作人类可读金额展示。
func (r AccountReconcileResult) MarshalJSON() ([]byte, error) {
	scale, err := money.AssetScale(r.Asset)
	if err != nil {
		scale = 1
	}
	format := func(units persistence.Units) string {
		out, formatErr := money.FormatUnits(int64(units), scale)
		if formatErr != nil {
			return strconv.FormatInt(int64(units), 10)
		}
		return out
	}
	return json.Marshal(struct {
		UserID               string   `json:"user_id"`
		Asset                string   `json:"asset"`
		Available            string   `json:"available"`
		Frozen               string   `json:"frozen"`
		Total                string   `json:"total"`
		ExpectedFrozen       string   `json:"expected_frozen"`
		FrozenDifference     string   `json:"frozen_difference"`
		Status               string   `json:"status"`
		Reason               string   `json:"reason"`
		OpenOrderCount       int      `json:"open_order_count"`
		ContributingOrderIDs []string `json:"contributing_order_ids,omitempty"`
		UnverifiableOrderIDs []string `json:"unverifiable_order_ids,omitempty"`
		TerminalUnsettledIDs []string `json:"terminal_unsettled_ids,omitempty"`
		LegacyLedgerRows     int      `json:"legacy_ledger_rows"`
	}{
		UserID:               r.UserID,
		Asset:                r.Asset,
		Available:            format(r.Available),
		Frozen:               format(r.Frozen),
		Total:                format(r.Total),
		ExpectedFrozen:       format(r.ExpectedFrozen),
		FrozenDifference:     format(r.FrozenDifference),
		Status:               string(r.Status),
		Reason:               r.Reason,
		OpenOrderCount:       r.OpenOrderCount,
		ContributingOrderIDs: r.ContributingOrderIDs,
		UnverifiableOrderIDs: r.UnverifiableOrderIDs,
		TerminalUnsettledIDs: r.TerminalUnsettledIDs,
		LegacyLedgerRows:     r.LegacyLedgerRows,
	})
}

// ReconcileReport 对账报告。
type ReconcileReport struct {
	GeneratedAt       time.Time
	Scope             string // "ALL" 或 userID
	TotalRows         int
	PassCount         int
	MismatchCount     int
	UnverifiableCount int
	ErrorCount        int
	Results           []AccountReconcileResult
}

// Reconciler 执行只读的账户级资金对账。
type Reconciler struct {
	repo      *persistence.ReconcileRepo
	batchSize int
}

// NewReconciler 创建只读对账器。
func NewReconciler(db *gorm.DB, batchSize int) *Reconciler {
	if batchSize <= 0 {
		batchSize = 200
	}
	return &Reconciler{
		repo:      persistence.NewReconcileRepo(db),
		batchSize: batchSize,
	}
}

// reconcileBucket 汇总一个 (user, asset) 的核对中间结果。
type reconcileBucket struct {
	available            persistence.Units
	frozen               persistence.Units
	total                persistence.Units
	expectedFrozen       persistence.Units
	legacyRows           int
	openOrderCount       int
	contributing         []string
	unverifiable         []string
	terminalUnsettled    []string
	unverifiableFlag     bool
	totalInvariantBroken bool
	negativeBalance      bool
}

// ReconcileAll 全账户、全资产对账（分页执行，避免一次性载入全部历史数据）。
func (r *Reconciler) ReconcileAll() (*ReconcileReport, error) {
	report := &ReconcileReport{GeneratedAt: time.Now(), Scope: "ALL"}

	offset := 0
	for {
		balances, err := r.repo.ListBalancesPage("", offset, r.batchSize)
		if err != nil {
			return nil, err
		}
		if len(balances) == 0 {
			break
		}
		results, err := r.reconcileBalances(balances)
		if err != nil {
			return nil, err
		}
		report.Results = append(report.Results, results...)

		offset += len(balances)
		if len(balances) < r.batchSize {
			break
		}
	}

	// 第二遍：发现“有应冻结订单但没有余额行”的账户（冻结资金无归属）。
	offset = 0
	for {
		keys, err := r.repo.ListActiveFrozenKeysPage("", offset, r.batchSize)
		if err != nil {
			return nil, err
		}
		if len(keys) == 0 {
			break
		}
		present, err := r.repo.GetBalancesByKeys(keys)
		if err != nil {
			return nil, err
		}
		var missing []persistence.BalanceModel
		for _, k := range keys {
			if _, ok := present[k]; !ok {
				missing = append(missing, persistence.BalanceModel{UserID: k.UserID, Asset: k.Asset})
			}
		}
		if len(missing) > 0 {
			results, err := r.reconcileBalances(missing)
			if err != nil {
				return nil, err
			}
			report.Results = append(report.Results, results...)
		}

		offset += len(keys)
		if len(keys) < r.batchSize {
			break
		}
	}

	summarize(report)
	return report, nil
}

// ReconcileAccount 单账户对账。
func (r *Reconciler) ReconcileAccount(userID string) (*ReconcileReport, error) {
	count, err := r.repo.CountBalances(userID)
	if err != nil {
		return nil, err
	}
	var balances []persistence.BalanceModel
	if count > 0 {
		balances, err = r.repo.ListBalancesPage(userID, 0, int(count))
		if err != nil {
			return nil, err
		}
	}

	results, err := r.reconcileBalances(balances)
	if err != nil {
		return nil, err
	}
	// 该账户有应冻结订单但没有余额行时也要报告，不能视为全部一致。
	keys, err := r.repo.ListActiveFrozenKeysPage(userID, 0, 1000)
	if err != nil {
		return nil, err
	}
	present, err := r.repo.GetBalancesByKeys(keys)
	if err != nil {
		return nil, err
	}
	var missing []persistence.BalanceModel
	for _, k := range keys {
		if _, ok := present[k]; !ok {
			missing = append(missing, persistence.BalanceModel{UserID: k.UserID, Asset: k.Asset})
		}
	}
	if len(missing) > 0 {
		extra, err := r.reconcileBalances(missing)
		if err != nil {
			return nil, err
		}
		results = append(results, extra...)
	}

	report := &ReconcileReport{GeneratedAt: time.Now(), Scope: userID, Results: results}
	summarize(report)
	return report, nil
}

func summarize(report *ReconcileReport) {
	sort.Slice(report.Results, func(i, j int) bool {
		if report.Results[i].UserID != report.Results[j].UserID {
			return report.Results[i].UserID < report.Results[j].UserID
		}
		return report.Results[i].Asset < report.Results[j].Asset
	})
	report.TotalRows = len(report.Results)
	for _, res := range report.Results {
		switch res.Status {
		case ReconcileStatusPass:
			report.PassCount++
		case ReconcileStatusMismatch:
			report.MismatchCount++
		case ReconcileStatusUnverifiable:
			report.UnverifiableCount++
		case ReconcileStatusError:
			report.ErrorCount++
		}
	}
}

func (r *Reconciler) reconcileBalances(rows []persistence.BalanceModel) ([]AccountReconcileResult, error) {
	userSet := make(map[string]struct{})
	for i := range rows {
		userSet[rows[i].UserID] = struct{}{}
	}
	userIDs := make([]string, 0, len(userSet))
	for u := range userSet {
		userIDs = append(userIDs, u)
	}

	orders, err := r.repo.ListUnsettledOrders(userIDs)
	if err != nil {
		return nil, err
	}

	orderIDs := make([]string, 0, len(orders))
	for i := range orders {
		orderIDs = append(orderIDs, orders[i].OrderID)
	}
	buySpent, err := r.repo.SumBuySpentByOrders(orderIDs)
	if err != nil {
		return nil, err
	}
	sellFilled, err := r.repo.SumSellQtyByOrders(orderIDs)
	if err != nil {
		return nil, err
	}
	legacyLedgers, err := r.repo.CountLegacyLedgerRows(userIDs)
	if err != nil {
		return nil, err
	}

	type orderContext struct {
		asset    string
		consumed persistence.Units
	}
	orderCtx := make(map[string]orderContext, len(orders))
	for i := range orders {
		o := &orders[i]
		asset := frozenAssetOf(o)
		var consumed persistence.Units
		if o.Side == "BUY" {
			consumed = buySpent[o.OrderID]
		} else {
			consumed = sellFilled[o.OrderID]
		}
		orderCtx[o.OrderID] = orderContext{asset: asset, consumed: consumed}
	}

	keyOf := func(userID, asset string) string { return userID + "\x00" + asset }
	buckets := make(map[string]*reconcileBucket)
	bucketOf := func(key string) *reconcileBucket {
		b, ok := buckets[key]
		if !ok {
			b = &reconcileBucket{}
			buckets[key] = b
		}
		return b
	}

	for i := range rows {
		row := &rows[i]
		b := bucketOf(keyOf(row.UserID, row.Asset))

		nextAvailable, addErr := persistence.AddUnits(b.available, row.Available)
		if addErr != nil {
			return nil, addErr
		}
		b.available = nextAvailable
		nextFrozen, addErr := persistence.AddUnits(b.frozen, row.Frozen)
		if addErr != nil {
			return nil, addErr
		}
		b.frozen = nextFrozen
		nextTotal, addErr := persistence.AddUnits(b.total, row.Total)
		if addErr != nil {
			return nil, addErr
		}
		b.total = nextTotal

		rowSum, sumErr := persistence.AddUnits(row.Available, row.Frozen)
		if sumErr != nil || rowSum != row.Total {
			b.totalInvariantBroken = true
		}
		if row.Available < 0 || row.Frozen < 0 || row.Total < 0 {
			b.negativeBalance = true
		}
		if m, ok := legacyLedgers[row.UserID]; ok {
			b.legacyRows += int(m[row.Asset])
		}
	}

	for i := range orders {
		o := &orders[i]
		asset := orderCtx[o.OrderID].asset
		if asset == "" {
			continue
		}
		b := bucketOf(keyOf(o.UserID, asset))
		b.openOrderCount++

		switch strings.TrimSpace(o.FundsSettlementState) {
		case persistence.FundsStateSettled:
			continue
		case persistence.FundsStateReconciliationNeeded:
			b.unverifiableFlag = true
			b.unverifiable = appendLimited(b.unverifiable, o.OrderID)
			continue
		}

		if o.Status == persistence.OrderStatusFilled ||
			o.Status == persistence.OrderStatusCanceled ||
			o.Status == persistence.OrderStatusExpired {
			// 订单已达终态但资金状态仍 OPEN：应释放的资金未释放，应冻结为 0。
			b.terminalUnsettled = appendLimited(b.terminalUnsettled, o.OrderID)
			continue
		}
		if o.InitialFrozenAmount <= 0 {
			// 历史订单没有初始冻结证据，无法可靠核算。
			b.unverifiableFlag = true
			b.unverifiable = appendLimited(b.unverifiable, o.OrderID)
			continue
		}

		// 应冻结 = 初始冻结 - 已成交累计 - 已释放，全部是同一资产的定点整数。
		expected, subErr := persistence.SubUnits(o.InitialFrozenAmount, orderCtx[o.OrderID].consumed)
		if subErr == nil {
			expected, subErr = persistence.SubUnits(expected, o.ReleasedAmount)
		}
		if subErr != nil || expected < 0 {
			// 消耗超过初始冻结或释放超额：账务异常，按 0 计入并标记为不可核实。
			expected = 0
			b.unverifiableFlag = true
			b.unverifiable = appendLimited(b.unverifiable, o.OrderID)
		}
		nextExpected, addErr := persistence.AddUnits(b.expectedFrozen, expected)
		if addErr != nil {
			return nil, addErr
		}
		b.expectedFrozen = nextExpected
		b.contributing = appendLimited(b.contributing, o.OrderID)
	}

	results := make([]AccountReconcileResult, 0, len(buckets))
	for key, b := range buckets {
		parts := strings.SplitN(key, "\x00", 2)
		diff, diffErr := persistence.SubUnits(b.frozen, b.expectedFrozen)
		if diffErr != nil {
			return nil, diffErr
		}
		res := AccountReconcileResult{
			UserID:               parts[0],
			Asset:                parts[1],
			Available:            b.available,
			Frozen:               b.frozen,
			Total:                b.total,
			ExpectedFrozen:       b.expectedFrozen,
			FrozenDifference:     diff,
			OpenOrderCount:       b.openOrderCount,
			ContributingOrderIDs: b.contributing,
			UnverifiableOrderIDs: b.unverifiable,
			TerminalUnsettledIDs: b.terminalUnsettled,
			LegacyLedgerRows:     b.legacyRows,
		}
		res.Status = statusOf(b, &res)
		res.Reason = reasonOf(b, &res)
		results = append(results, res)
	}
	return results, nil
}

func appendLimited(list []string, id string) []string {
	if len(list) >= 20 {
		return list
	}
	return append(list, id)
}

func frozenAssetOf(o *persistence.OrderModel) string {
	if o.FrozenAsset != "" {
		return o.FrozenAsset
	}
	if o.Side == "BUY" {
		return getQuoteAsset(o.Symbol)
	}
	return getBaseAsset(o.Symbol)
}

// totalInvariantHolds 判断 Total == Available + Frozen（严格整数相等）。
func totalInvariantHolds(res *AccountReconcileResult) bool {
	sum, err := persistence.AddUnits(res.Available, res.Frozen)
	if err != nil {
		return false
	}
	return sum == res.Total
}

// statusOf 决定对账状态。
// 明确可判定的差异（Total 不变式破坏、负余额、终态订单资金未结算）优先判 MISMATCH；
// 存在历史数据不足（RECONCILIATION_REQUIRED / 初始冻结未知）时，冻结差额不能作为
// 确定性结论，判为 UNVERIFIABLE，绝不降级为 PASS。
func statusOf(b *reconcileBucket, res *AccountReconcileResult) ReconcileStatus {
	inFrozenMismatch := res.Frozen != b.expectedFrozen
	inTotalMismatch := !totalInvariantHolds(res)
	if b.totalInvariantBroken || inTotalMismatch || b.negativeBalance {
		return ReconcileStatusMismatch
	}
	if len(b.terminalUnsettled) > 0 {
		return ReconcileStatusMismatch
	}
	if inFrozenMismatch {
		if b.unverifiableFlag {
			return ReconcileStatusUnverifiable
		}
		return ReconcileStatusMismatch
	}
	if b.unverifiableFlag {
		return ReconcileStatusUnverifiable
	}
	return ReconcileStatusPass
}

func reasonOf(b *reconcileBucket, res *AccountReconcileResult) string {
	var parts []string
	if b.totalInvariantBroken || !totalInvariantHolds(res) {
		parts = append(parts, "Total 不等于 Available + Frozen")
	}
	if b.negativeBalance {
		parts = append(parts, "存在负余额")
	}
	if res.Frozen != b.expectedFrozen {
		parts = append(parts, "实际冻结与应冻结不一致")
	}
	if len(b.terminalUnsettled) > 0 {
		parts = append(parts, "存在订单已终态但资金未结算")
	}
	if b.unverifiableFlag {
		parts = append(parts, "存在历史数据不足的订单，无法可靠核算")
	}
	if b.legacyRows > 0 {
		parts = append(parts, "存在缺少事件标识的历史流水（仅提示，不参与金额核算）")
	}
	if len(parts) == 0 {
		return "核对通过"
	}
	return strings.Join(parts, "; ")
}
