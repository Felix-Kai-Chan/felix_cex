import { useCallback, useEffect, useRef, useState } from 'react'
import { getTicker } from '../api/market.js'
import { marketWS } from '../marketws/client.js'
import { formatPrice, timestampMs, EMPTY_PLACEHOLDER } from '../utils/format.js'

const SYMBOL = 'BTCUSDT'
const CHANNEL = `ticker@${SYMBOL}`

export default function TopBar({ page, onNavigate, pages, user, onLogout }) {
  const [lastPrice, setLastPrice] = useState(null)
  const [loading, setLoading] = useState(true)

  // 已接受的最新行情更新时间（毫秒），避免较旧 REST 覆盖较新 WS。
  const lastUpdatedMsRef = useRef(0)

  const acceptTicker = useCallback((data) => {
    if (!data) {
      return
    }
    const incomingMs = timestampMs(data.updated_at)
    if (incomingMs !== null && lastUpdatedMsRef.current > 0 && incomingMs < lastUpdatedMsRef.current) {
      return
    }
    if (incomingMs !== null) {
      lastUpdatedMsRef.current = Math.max(lastUpdatedMsRef.current, incomingMs)
    }
    setLastPrice(data.last_price)
    setLoading(false)
  }, [])

  const onTicker = useCallback(
    (message) => {
      acceptTicker(message.data)
    },
    [acceptTicker]
  )

  useEffect(() => {
    let cancelled = false
    const controller = new AbortController()

    getTicker(SYMBOL, { signal: controller.signal })
      .then((data) => {
        if (!cancelled) {
          acceptTicker(data)
        }
      })
      .catch((err) => {
        if (err && err.name === 'AbortError') return
        if (!cancelled) setLoading(false)
      })

    marketWS.subscribe(CHANNEL, onTicker)
    marketWS.connect().catch(() => {
      /* 重连由管理器负责 */
    })

    return () => {
      cancelled = true
      controller.abort()
      marketWS.unsubscribe(CHANNEL, onTicker)
    }
  }, [acceptTicker, onTicker])

  const priceText = lastPrice ? formatPrice(lastPrice, { fractionDigits: 2 }) : EMPTY_PLACEHOLDER

  return (
    <header className="topbar">
      <div className="topbar-brand">
        <span className="brand-mark">F</span>
        <span className="brand-text">
          <span className="brand-name">FELIX CEX</span>
          <span className="brand-sub">DIGITAL ASSET EXCHANGE</span>
        </span>
      </div>
      <nav className="topbar-nav">
        {pages.map((p) => (
          <button
            key={p.key}
            className={`nav-tab${page === p.key ? ' active' : ''}`}
            onClick={() => onNavigate(p.key)}
          >
            {p.label}
          </button>
        ))}
      </nav>
      <div className="topbar-right">
        <div className="topbar-stat">
          <span className="label">账户</span>
          <span className="value">{user || EMPTY_PLACEHOLDER}</span>
        </div>
        <div className="topbar-stat">
          <span className="label">BTC/USDT 外部参考价 · Binance</span>
          <span className="value">{loading && !lastPrice ? EMPTY_PLACEHOLDER : priceText}</span>
        </div>
        <button type="button" className="btn btn-sm topbar-logout" onClick={onLogout}>
          退出登录
        </button>
      </div>
    </header>
  )
}
