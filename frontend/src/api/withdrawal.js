import { request } from './trade.js'

export const WITHDRAWAL_REFRESH_INTERVAL_MS = 15000

export async function createWithdrawal({ amount, signal, idempotencyKey }) {
  return request('/api/v1/me/withdrawals', {
    method: 'POST',
    body: { asset: 'ETH', amount },
    signal,
    headers: idempotencyKey ? { 'Idempotency-Key': idempotencyKey } : undefined,
  })
}

export async function listWithdrawals({ limit = 20, offset = 0, signal } = {}) {
  const payload = await request('/api/v1/me/withdrawals', { params: { limit, offset }, signal })
  return Array.isArray(payload?.items) ? payload.items : []
}
