package service

import (
	"encoding/json"
	"fmt"
	"time"

	"cex-backend/internal/engine"
	"cex-backend/internal/mq"
	"cex-backend/internal/persistence"

	"gorm.io/gorm"
)

func (s *OrderService) settleCreateOrderTx(
	tx *gorm.DB,
	settlementID string,
	order *engine.Order,
	status string,
	trades []engine.Trade,
	orderType engine.OrderType,
	side engine.Side,
	tif engine.TimeInForce,
	quoteAsset, baseAsset string,
	symbol string,
) error {
	if order == nil {
		return fmt.Errorf("成交结算订单为空")
	}
	if order.Amount <= 0 || order.Remaining < 0 || order.Remaining > order.Amount {
		return fmt.Errorf("成交结算订单数量非法: order=%s amount=%d remaining=%d", order.ID, order.Amount, order.Remaining)
	}
	if orderType == engine.TypeLimit && order.Price <= 0 {
		return fmt.Errorf("成交结算拒绝零价格限价订单: order=%s price=%d", order.ID, order.Price)
	}
	if orderType != engine.TypeLimit && orderType != engine.TypeMarket {
		return fmt.Errorf("成交结算订单类型非法: order=%s type=%s", order.ID, orderType)
	}

	releaseCandidates := make(map[string]string)

	for _, trade := range trades {
		if trade.Price <= 0 || trade.Quantity <= 0 {
			return fmt.Errorf("成交结算拒绝非法成交: trade=%s price=%d quantity=%d", trade.TradeID, trade.Price, trade.Quantity)
		}
		// TradeID 是 Ledger 事件唯一标识的组成部分，缺失会导致事件标识失去区分度。
		if trade.TradeID == "" {
			return fmt.Errorf("成交结算拒绝缺少 TradeID 的成交: buy=%s sell=%s", trade.BuyOrder, trade.SellOrder)
		}

		if err := s.repo.SaveTradeWithSettlementTx(
			tx, settlementID, trade.TradeID, trade.BuyOrder, trade.SellOrder,
			trade.Price, trade.Quantity, trade.Timestamp,
		); err != nil {
			return err
		}

		// 成交金额 = 价格单位 × 数量单位（定点整数，溢出即失败，绝不用浮点近似）。
		tradeAmount, err := persistence.MulUnits(persistence.Units(trade.Price), persistence.Units(trade.Quantity))
		if err != nil {
			return fmt.Errorf("成交金额计算失败: trade=%s: %w", trade.TradeID, err)
		}
		tradeQty := persistence.Units(trade.Quantity)

		if err := s.balanceRepo.DeductFrozenTx(tx, trade.BuyUserID, quoteAsset, tradeAmount); err != nil {
			return err
		}
		if err := s.balanceRepo.AddBalanceTx(tx, trade.BuyUserID, baseAsset, tradeQty); err != nil {
			return err
		}
		if err := s.balanceRepo.DeductFrozenTx(tx, trade.SellUserID, baseAsset, tradeQty); err != nil {
			return err
		}
		if err := s.balanceRepo.AddBalanceTx(tx, trade.SellUserID, quoteAsset, tradeAmount); err != nil {
			return err
		}

		if err := s.recordBalanceMove(tx, settlementID, trade.BuyOrder, trade.BuyUserID, quoteAsset, 0, -tradeAmount, "TRADE", trade.TradeID); err != nil {
			return err
		}
		if err := s.recordBalanceMove(tx, settlementID, trade.BuyOrder, trade.BuyUserID, baseAsset, tradeQty, 0, "TRADE", trade.TradeID); err != nil {
			return err
		}
		if err := s.recordBalanceMove(tx, settlementID, trade.SellOrder, trade.SellUserID, baseAsset, 0, -tradeQty, "TRADE", trade.TradeID); err != nil {
			return err
		}
		if err := s.recordBalanceMove(tx, settlementID, trade.SellOrder, trade.SellUserID, quoteAsset, tradeAmount, 0, "TRADE", trade.TradeID); err != nil {
			return err
		}

		buyerRole := "MAKER"
		if trade.BuyOrder == order.ID {
			buyerRole = "TAKER"
		}
		sellerRole := "MAKER"
		if trade.SellOrder == order.ID {
			sellerRole = "TAKER"
		}

		var buyerOrder persistence.OrderModel
		if err := s.repo.GetOrderByIDForUpdateTx(tx, trade.BuyOrder, &buyerOrder); err != nil {
			return fmt.Errorf("读取买方订单失败: %w", err)
		}
		beforeStatus := buyerOrder.Status
		beforeRemaining := buyerOrder.Remaining
		if err := s.recordSettlementOrder(tx, settlementID, buyerOrder.OrderID, buyerRole, beforeStatus, beforeRemaining); err != nil {
			return err
		}

		newRemaining := buyerOrder.Remaining - trade.Quantity
		buyerStatus := persistence.OrderStatusNew
		if newRemaining == 0 {
			buyerStatus = persistence.OrderStatusFilled
		} else if newRemaining < buyerOrder.Amount {
			buyerStatus = persistence.OrderStatusPartiallyFilled
		}
		if err := s.repo.UpdateOrderTx(tx, trade.BuyOrder, newRemaining, buyerStatus); err != nil {
			return err
		}
		if err := s.settlementRepo.UpdateSettlementOrderAfterTx(tx, settlementID, buyerOrder.OrderID, buyerStatus, newRemaining); err != nil {
			return err
		}

		if newRemaining == 0 {
			reason := persistence.FundsReasonFullFill
			if buyerOrder.Side == "BUY" && buyerOrder.OrderType == "LIMIT" && buyerOrder.TimeInForce == "GTC" {
				reason = persistence.FundsReasonPriceImprovement
			}
			releaseCandidates[trade.BuyOrder] = reason
		}

		var sellerOrder persistence.OrderModel
		if err := s.repo.GetOrderByIDForUpdateTx(tx, trade.SellOrder, &sellerOrder); err != nil {
			return fmt.Errorf("读取卖方订单失败: %w", err)
		}
		beforeStatus = sellerOrder.Status
		beforeRemaining = sellerOrder.Remaining
		if err := s.recordSettlementOrder(tx, settlementID, sellerOrder.OrderID, sellerRole, beforeStatus, beforeRemaining); err != nil {
			return err
		}

		sellerNewRemaining := sellerOrder.Remaining - trade.Quantity
		sellerStatus := persistence.OrderStatusNew
		if sellerNewRemaining == 0 {
			sellerStatus = persistence.OrderStatusFilled
		} else if sellerNewRemaining < sellerOrder.Amount {
			sellerStatus = persistence.OrderStatusPartiallyFilled
		}
		if err := s.repo.UpdateOrderTx(tx, trade.SellOrder, sellerNewRemaining, sellerStatus); err != nil {
			return err
		}
		if err := s.settlementRepo.UpdateSettlementOrderAfterTx(tx, settlementID, sellerOrder.OrderID, sellerStatus, sellerNewRemaining); err != nil {
			return err
		}
		if sellerNewRemaining == 0 {
			releaseCandidates[trade.SellOrder] = persistence.FundsReasonFullFill
		}

		if err := s.recordTradeLedger(tx, settlementID, trade.BuyUserID, quoteAsset, -tradeAmount, "TRADE", trade.BuyOrder, trade.TradeID,
			fmt.Sprintf("买入 %d 数量，价格 %d", trade.Quantity, trade.Price)); err != nil {
			return err
		}
		if err := s.recordTradeLedger(tx, settlementID, trade.BuyUserID, baseAsset, tradeQty, "TRADE", trade.BuyOrder, trade.TradeID,
			fmt.Sprintf("买入到账 %d %s", trade.Quantity, baseAsset)); err != nil {
			return err
		}
		if err := s.recordTradeLedger(tx, settlementID, trade.SellUserID, baseAsset, -tradeQty, "TRADE", trade.SellOrder, trade.TradeID,
			fmt.Sprintf("卖出 %d 数量，价格 %d", trade.Quantity, trade.Price)); err != nil {
			return err
		}
		if err := s.recordTradeLedger(tx, settlementID, trade.SellUserID, quoteAsset, tradeAmount, "TRADE", trade.SellOrder, trade.TradeID,
			fmt.Sprintf("卖出到账 %d %s", trade.Quantity, quoteAsset)); err != nil {
			return err
		}

		event := mq.OrderEvent{
			EventID:    fmt.Sprintf("evt_%d", time.Now().UnixNano()),
			EventType:  mq.EventTradeFilled,
			OrderID:    trade.BuyOrder,
			UserID:     trade.BuyUserID,
			Symbol:     symbol,
			Side:       "BUY",
			TradeID:    trade.TradeID,
			BuyOrder:   trade.BuyOrder,
			SellOrder:  trade.SellOrder,
			BuyUserID:  trade.BuyUserID,
			SellUserID: trade.SellUserID,
			Price:      trade.Price,
			Amount:     trade.Quantity,
			Status:     "FILLED",
			Timestamp:  trade.Timestamp,
		}
		payload, _ := json.Marshal(event)
		outboxMsg := &persistence.OutboxModel{
			AggregateID:  trade.TradeID,
			SettlementID: settlementID,
			KafkaKey:     symbol,
			Topic:        s.kafkaTopic,
			Payload:      string(payload),
			Status:       "PENDING",
		}
		if err := s.outboxRepo.Create(tx, outboxMsg); err != nil {
			return err
		}
	}

	if err := s.recordSettlementOrder(tx, settlementID, order.ID, "TAKER", persistence.OrderStatusNew, order.Amount); err != nil {
		return err
	}
	if err := s.repo.UpdateOrderTx(tx, order.ID, order.Remaining, status); err != nil {
		return err
	}
	if err := s.settlementRepo.UpdateSettlementOrderAfterTx(tx, settlementID, order.ID, status, order.Remaining); err != nil {
		return err
	}

	if order.Remaining == 0 {
		reason := persistence.FundsReasonFullFill
		if side == engine.Buy && orderType == engine.TypeLimit && tif == engine.TIFGTC {
			reason = persistence.FundsReasonPriceImprovement
		}
		releaseCandidates[order.ID] = reason
	} else if terminalTIF(tif, orderType) {
		reason := persistence.FundsReasonIOC
		switch {
		case orderType == engine.TypeMarket:
			reason = persistence.FundsReasonMarket
		case tif == engine.TIFFOK:
			reason = persistence.FundsReasonFOK
		case tif == engine.TIFGTD:
			reason = persistence.FundsReasonGTDExpired
		}
		releaseCandidates[order.ID] = reason
	}

	for orderID, reason := range releaseCandidates {
		if _, err := s.ReleaseOrderFundsTx(tx, orderID, reason, settlementID); err != nil {
			return err
		}
	}

	return nil
}

func terminalTIF(tif engine.TimeInForce, orderType engine.OrderType) bool {
	return tif == engine.TIFIOC || tif == engine.TIFFOK || tif == engine.TIFGTD || orderType == engine.TypeMarket
}

func (s *OrderService) recordSettlementOrder(tx *gorm.DB, settlementID, orderID, role, beforeStatus string, beforeRemaining int64) error {
	return s.settlementRepo.RecordSettlementOrderTx(tx, &persistence.OrderSettlementOrderModel{
		SettlementID:    settlementID,
		OrderID:         orderID,
		Role:            role,
		StatusBefore:    beforeStatus,
		StatusAfter:     beforeStatus,
		RemainingBefore: beforeRemaining,
		RemainingAfter:  beforeRemaining,
		CreatedAt:       time.Now(),
	})
}

func (s *OrderService) recordBalanceMove(tx *gorm.DB, settlementID, orderID, userID, asset string, availableDelta, frozenDelta persistence.Units, reason, tradeID string) error {
	return s.settlementRepo.RecordBalanceMoveTx(tx, &persistence.OrderSettlementBalanceMoveModel{
		SettlementID:   settlementID,
		OrderID:        orderID,
		UserID:         userID,
		Asset:          asset,
		AvailableDelta: availableDelta,
		FrozenDelta:    frozenDelta,
		Reason:         reason,
		TradeID:        tradeID,
		CreatedAt:      time.Now(),
	})
}

func (s *OrderService) recordTradeLedger(tx *gorm.DB, settlementID, userID, asset string, amount persistence.Units, ledgerType, orderID, tradeID, desc string) error {
	bal, err := s.balanceRepo.GetBalanceTx(tx, userID, asset)
	if err != nil {
		return fmt.Errorf("读取成交后余额失败: %w", err)
	}
	// 一笔成交产生 4 条合法流水（买方/卖方 × base/quote），
	// 因此事件标识必须同时包含 TradeID、订单与资产，避免误伤同一成交的其它流水。
	eventID := fmt.Sprintf("trade:%s:%s:%s", tradeID, orderID, asset)
	return s.ledger.RecordSettlementTx(tx, userID, asset, amount, bal.Available, bal.Frozen,
		ledgerType, orderID, tradeID, settlementID, "", eventID, desc)
}
