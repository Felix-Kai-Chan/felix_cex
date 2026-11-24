import { useEffect, useState } from 'react'
import { getBalances } from '../api/trade.js'
import { formatDecimal, EMPTY_PLACEHOLDER } from '../utils/format.js'

const USDT_DIGITS = 2
const BTC_DIGITS = 8

// 余额轮询间隔：私有 WebSocket 不推送资金变动（成交是本项目当前缺口），
// 因此用轻量 REST 轮询保证余额不会长期停留在旧值。
const POLL_INTERVAL_MS = 10000

function fmt(value, digits) {
  if (value === null || value === undefined || value === '') {
    return EMPTY_PLACEHOLDER
  }
  return formatDecimal(value, { fractionDigits: digits, fixed: true })
}

// 展示真实账户余额（来自交易后端 /api/v1/balance），不使用 Mock 数据。
// refreshKey 变化（下单/撤单/私有推送）时立刻重新拉取。
export default function BalanceStrip({ refreshKey = 0 }) {
  const [balances, setBalances] = useState({ USDT: null, BTC: null })
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')

  useEffect(() => {
    let cancelled = false
    const controller = new AbortController()
    let inFlight = false

    async function load() {
      if (inFlight) {
        return
      }
      inFlight = true
      try {
        const result = await getBalances(['USDT', 'BTC'], { signal: controller.signal })
        if (cancelled) return
        setBalances({ USDT: result.USDT ?? null, BTC: result.BTC ?? null })
        setError('')
      } catch (err) {
        if (err && err.name === 'AbortError') return
        if (!cancelled) {
          setError(err && err.message ? err.message : '余额加载失败')
        }
      } finally {
        inFlight = false
        if (!cancelled) setLoading(false)
      }
    }

    load()
    const timer = setInterval(load, POLL_INTERVAL_MS)
    return () => {
      cancelled = true
      controller.abort()
      clearInterval(timer)
    }
  }, [refreshKey])

  const usdt = balances.USDT
  const btc = balances.BTC
  const pending = loading && !usdt && !btc

  return (
    <div className="balance-strip">
      <div className="balance-cell">
        <span className="label">USDT 可用</span>
        <span className="value">{pending ? EMPTY_PLACEHOLDER : fmt(usdt?.available, USDT_DIGITS)}</span>
      </div>
      <div className="balance-cell">
        <span className="label">USDT 冻结</span>
        <span className="value">{pending ? EMPTY_PLACEHOLDER : fmt(usdt?.frozen, USDT_DIGITS)}</span>
      </div>
      <div className="balance-cell">
        <span className="label">USDT 合计</span>
        <span className="value">{pending ? EMPTY_PLACEHOLDER : fmt(usdt?.total, USDT_DIGITS)}</span>
      </div>
      <div className="balance-cell">
        <span className="label">BTC 可用</span>
        <span className="value">{pending ? EMPTY_PLACEHOLDER : fmt(btc?.available, BTC_DIGITS)}</span>
      </div>
      <div className="balance-cell">
        <span className="label">BTC 冻结</span>
        <span className="value">{pending ? EMPTY_PLACEHOLDER : fmt(btc?.frozen, BTC_DIGITS)}</span>
      </div>
      <div className="balance-cell" style={{ marginLeft: 'auto' }}>
        <span className="label">
          BTC 合计
          {error ? <span className="balance-error"> · {error}</span> : null}
        </span>
        <span className="value">{pending ? EMPTY_PLACEHOLDER : fmt(btc?.total, BTC_DIGITS)}</span>
      </div>
    </div>
  )
}
