package service

import (
	"encoding/json"
	"fmt"
	"time"

	"cex-backend/internal/mq"
	"cex-backend/internal/persistence"

	"gorm.io/gorm"
)

// TerminateOrderTx 负责订单状态迁移、统一资金释放和终止 Outbox。
// 它不修改内存订单簿，也不追加 WAL；这些动作由交易编排层和 Worker 完成。
func (s *OrderService) TerminateOrderTx(tx *gorm.DB, orderID, targetStatus, reason, settlementID string) (*FundReleaseResult, error) {
	if targetStatus != persistence.OrderStatusCanceled && targetStatus != persistence.OrderStatusExpired {
		return nil, fmt.Errorf("不支持的终止状态: %s", targetStatus)
	}

	var order persistence.OrderModel
	if err := s.repo.GetOrderByIDForUpdateTx(tx, orderID, &order); err != nil {
		return nil, fmt.Errorf("锁定终止订单失败: %w", err)
	}
	if order.Status != persistence.OrderStatusNew && order.Status != persistence.OrderStatusPartiallyFilled {
		return nil, fmt.Errorf("订单状态 %s 不支持终止", order.Status)
	}

	result := tx.Model(&persistence.OrderModel{}).
		Where("order_id = ? AND status IN ?", orderID, []string{persistence.OrderStatusNew, persistence.OrderStatusPartiallyFilled}).
		Updates(map[string]interface{}{
			"status":     targetStatus,
			"updated_at": time.Now(),
		})
	if result.Error != nil {
		return nil, fmt.Errorf("更新终止订单状态失败: %w", result.Error)
	}
	if result.RowsAffected != 1 {
		return nil, fmt.Errorf("更新终止订单状态失败: 期望 1 行，实际 %d 行", result.RowsAffected)
	}

	release, err := s.ReleaseOrderFundsTx(tx, orderID, reason, settlementID)
	if err != nil {
		return nil, err
	}

	if err := s.writeTerminalOutboxTx(tx, &order, targetStatus, settlementID); err != nil {
		return nil, err
	}
	return release, nil
}

// ExpireGTDOrderTx 校验 GTD 到期后调用统一终止逻辑。
func (s *OrderService) ExpireGTDOrderTx(tx *gorm.DB, orderID, settlementID string, nowMillis int64) (*FundReleaseResult, error) {
	var order persistence.OrderModel
	if err := s.repo.GetOrderByIDForUpdateTx(tx, orderID, &order); err != nil {
		return nil, fmt.Errorf("锁定 GTD 订单失败: %w", err)
	}
	if order.TimeInForce != "GTD" || order.OrderType != "LIMIT" {
		return nil, fmt.Errorf("订单不是 GTD LIMIT: %s/%s", order.OrderType, order.TimeInForce)
	}
	if order.Status != persistence.OrderStatusNew && order.Status != persistence.OrderStatusPartiallyFilled {
		return nil, fmt.Errorf("GTD 订单状态 %s 不需要过期", order.Status)
	}
	if order.ExpireAt <= 0 || order.ExpireAt > nowMillis {
		return nil, fmt.Errorf("GTD 订单尚未到期: expire_at=%d now=%d", order.ExpireAt, nowMillis)
	}

	return s.TerminateOrderTx(tx, orderID, persistence.OrderStatusExpired, persistence.FundsReasonGTDExpired, settlementID)
}

func (s *OrderService) writeTerminalOutboxTx(tx *gorm.DB, order *persistence.OrderModel, targetStatus, settlementID string) error {
	event := mq.OrderEvent{
		EventID:     fmt.Sprintf("evt_%d", time.Now().UnixNano()),
		EventType:   mq.EventOrderCancelled,
		OrderID:     order.OrderID,
		UserID:      order.UserID,
		Symbol:      order.Symbol,
		Side:        order.Side,
		OrderType:   order.OrderType,
		TimeInForce: order.TimeInForce,
		ExpireAt:    order.ExpireAt,
		Price:       order.Price,
		Amount:      order.Remaining,
		Status:      targetStatus,
		Timestamp:   time.Now().UnixMilli(),
	}
	payload, err := json.Marshal(event)
	if err != nil {
		return fmt.Errorf("终止事件序列化失败: %w", err)
	}
	return s.outboxRepo.Create(tx, &persistence.OutboxModel{
		AggregateID:  order.OrderID,
		SettlementID: settlementID,
		KafkaKey:     order.Symbol,
		Topic:        s.kafkaTopic,
		Payload:      string(payload),
		Status:       "PENDING",
	})
}
