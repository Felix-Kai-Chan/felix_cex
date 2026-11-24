import { useCallback, useEffect, useRef, useState } from 'react'
import { getTicker } from '../api/market.js'
import { marketWS } from '../marketws/client.js'
import { formatPrice, formatQuantity, formatAmount, timestampMs, decimalSign, EMPTY_PLACEHOLDER } from '../utils/format.js'

const SYMBOL = 'BTCUSDT'
const CHANNEL = `ticker@${SYMBOL}`

// 涨跌幅：按字符串判断正负并固定两位小数，全程不经过 Number 处理金额。
function formatChange(raw) {
  if (raw === null || raw === undefined || raw === '') {
    return EMPTY_PLACEHOLDER
  }
  const isNegative = decimalSign(raw) < 0
  const formatted = formatPrice(raw, { fractionDigits: 2, fixed: true })
  return `${isNegative ? '' : '+'}${formatted}%`
}

function changeClass(raw) {
  if (raw === null || raw === undefined || raw === '') {
    return ''
  }
  return decimalSign(raw) < 0 ? 'down' : 'up'
}

export default function MarketHeader() {
  const [ticker, setTicker] = useState(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [wsStatus, setWsStatus] = useState('connecting')

  // 已接受的最新行情更新时间（毫秒），用于避免较旧的 REST 覆盖较新的 WS。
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
    setTicker(data)
    setError('')
    setLoading(false)
  }, [])

  const onTicker = useCallback(
    (message) => {
      setWsStatus('live')
      acceptTicker(message.data)
    },
    [acceptTicker]
  )

  useEffect(() => {
    let cancelled = false
    const controller = new AbortController()

    async function loadInitial() {
      try {
        const data = await getTicker(SYMBOL, { signal: controller.signal })
        if (!cancelled) {
          acceptTicker(data)
          setError('')
        }
      } catch (err) {
        if (err && err.name === 'AbortError') {
          return
        }
        if (!cancelled) {
          setError(err && err.message ? err.message : '行情加载失败')
        }
      } finally {
        if (!cancelled) {
          setLoading(false)
        }
      }
    }

    loadInitial()

    // 通过共享 WebSocket 管理器订阅实时 ticker。
    marketWS.subscribe(CHANNEL, onTicker)
    marketWS
      .connect()
      .then(() => {
        if (!cancelled) setWsStatus((prev) => (prev === 'live' ? prev : 'connected'))
      })
      .catch(() => {
        if (!cancelled) setWsStatus('disconnected')
      })

    return () => {
      cancelled = true
      controller.abort()
      marketWS.unsubscribe(CHANNEL, onTicker)
    }
  }, [acceptTicker, onTicker])

  // 优先展示实时数据；缺失时回退到占位符，绝不展示 Mock 值。
  const price = ticker ? ticker.last_price : null
  const priceClass = ticker ? changeClass(ticker.change_percent_24h) : ''

  // 顶部状态标示：区分实时 / 连接中 / 离线 / 加载失败。
  let statusText = '连接中'
  if (loading) statusText = '加载中'
  if (error) statusText = '行情不可用'
  if (wsStatus === 'live') statusText = '实时行情'
  else if (wsStatus === 'disconnected') statusText = '连接断开'

  return (
    <div className="market-header">
      <div className="symbol-block">
        <span className="symbol-name">{ticker ? ticker.symbol : 'BTCUSDT'}</span>
        <span className="symbol-sub">BTC / USDT · Spot</span>
      </div>

      <div className="price-block">
        <span className="label">
          外部参考价 · Binance <span className="tag-ref">{statusText}</span>
        </span>
        <span className={`value large ${priceClass}`}>
          {price ? formatPrice(price, { fractionDigits: 2 }) : EMPTY_PLACEHOLDER}
        </span>
      </div>

      <div className="market-stats">
        <div className="market-stat">
          <span className="label">24h 涨跌</span>
          <span className={`value ${ticker ? changeClass(ticker.change_percent_24h) : ''}`}>
            {ticker ? formatChange(ticker.change_percent_24h) : EMPTY_PLACEHOLDER}
          </span>
        </div>
        <div className="market-stat">
          <span className="label">24h 最高</span>
          <span className="value">
            {ticker ? formatPrice(ticker.high_24h, { fractionDigits: 2 }) : EMPTY_PLACEHOLDER}
          </span>
        </div>
        <div className="market-stat">
          <span className="label">24h 最低</span>
          <span className="value">
            {ticker ? formatPrice(ticker.low_24h, { fractionDigits: 2 }) : EMPTY_PLACEHOLDER}
          </span>
        </div>
        <div className="market-stat">
          <span className="label">24h 成交量 (BTC)</span>
          <span className="value">
            {ticker ? formatQuantity(ticker.volume_24h, { fractionDigits: 2 }) : EMPTY_PLACEHOLDER}
          </span>
        </div>
        <div className="market-stat">
          <span className="label">24h 成交额 (USDT)</span>
          <span className="value">
            {ticker ? formatAmount(ticker.quote_volume_24h, { fractionDigits: 2 }) : EMPTY_PLACEHOLDER}
          </span>
        </div>
      </div>
    </div>
  )
}
