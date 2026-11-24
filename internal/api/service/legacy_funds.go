package service

import "cex-backend/internal/persistence"

// MarkLegacyFundsState 保留 service 层入口，底层迁移逻辑在 persistence。
func (s *OrderService) MarkLegacyFundsState() error {
	return persistence.MarkLegacyFundsState(s.db)
}
