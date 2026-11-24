import { useCallback, useEffect, useRef, useState } from 'react'
import { getDepth } from '../api/market.js'
import { marketWS } from '../marketws/client.js'
import {
  formatPrice,
  formatBookPrice,
  formatQuantity,
  toChartNumber,
  timestampMs,
  compareDecimal,
  addDecimalStrings,
  EMPTY_PLACEHOLDER,
} from '../utils/format.js'

const SYMBOL = 'BTCUSDT'
const CHANNEL = `depth@${SYMBOL}`
const LEVELS = 12

// 中间分隔行的展示精度：按交易对登记，仅影响本组件中间行的 UI 精度，
// 不是全局规则，也不改变原始 depth 数据或 API 返回。
const BOOK_PRICE_DISPLAY_DECIMALS = { BTCUSDT: 2 }
const BOOK_PRICE_DECIMALS = Object.prototype.hasOwnProperty.call(
  BOOK_PRICE_DISPLAY_DECIMALS,
  SYMBOL
)
  ? BOOK_PRICE_DISPLAY_DECIMALS[SYMBOL]
  : null

// 防御性排序：以服务端排序为准，这里按字符串价格再排一次，避免脏数据导致错序。
// bids 价格降序、asks 价格升序；纯字符串比较，不经过 Number。
function sortLevels(levels, side) {
  const arr = Array.isArray(levels) ? [...levels] : []
  arr.sort((a, b) =>
    side === 'bids' ? compareDecimal(b.price, a.price) : compareDecimal(a.price, b.price)
  )
  return arr
}

// 进度条宽度所需的展示层数值转换（唯一允许在此组件对数量取 Number 的地方）。
function depthRatio(quantity, maxQuantity) {
  const value = toChartNumber(quantity)
  if (value === null || maxQuantity <= 0) {
    return 0
  }
  return Math.min(100, (value / maxQuantity) * 100)
}

export default function OrderBook() {
  const [depth, setDepth] = useState(null)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [wsStatus, setWsStatus] = useState('connecting')

  // 记录已接受的最新 last_update_id / updated_at，拒绝旧数据覆盖新数据。
  const lastIdRef = useRef(0)
  const lastUpdatedMsRef = useRef(0)

  const acceptDepth = useCallback((incoming) => {
    if (!incoming) {
      return
    }
    const incomingId = typeof incoming.last_update_id === 'number' ? incoming.last_update_id : 0
    const incomingMs = timestampMs(incoming.updated_at) ?? 0

    // 优先用 last_update_id 比较；缺失时回退到 updated_at。
    if (lastIdRef.current > 0 && incomingId > 0) {
      if (incomingId < lastIdRef.current) {
        return
      }
    } else if (lastUpdatedMsRef.current > 0 && incomingMs > 0 && incomingMs < lastUpdatedMsRef.current) {
      return
    }

    if (incomingId > 0) {
      lastIdRef.current = Math.max(lastIdRef.current, incomingId)
    }
    if (incomingMs > 0) {
      lastUpdatedMsRef.current = Math.max(lastUpdatedMsRef.current, incomingMs)
    }

    setDepth(incoming)
    setError('')
    setLoading(false)
  }, [])

  const onDepth = useCallback(
    (message) => {
      if (message.type !== 'depth') {
        return
      }
      setWsStatus('live')
      acceptDepth(message.data)
    },
    [acceptDepth]
  )

  useEffect(() => {
    let cancelled = false
    const controller = new AbortController()

    async function loadInitial() {
      try {
        const data = await getDepth(SYMBOL, LEVELS, { signal: controller.signal })
        if (!cancelled) {
          acceptDepth(data)
        }
      } catch (err) {
        if (err && err.name === 'AbortError') {
          return
        }
        if (!cancelled) {
          setError(err && err.message ? err.message : '盘口加载失败')
          setLoading(false)
        }
      }
    }

    loadInitial()

    marketWS.subscribe(CHANNEL, onDepth)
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
      marketWS.unsubscribe(CHANNEL, onDepth)
    }
  }, [acceptDepth, onDepth])

  const bidsRaw = depth ? sortLevels(depth.bids, 'bids').slice(0, LEVELS) : []
  const asksRaw = depth ? sortLevels(depth.asks, 'asks').slice(0, LEVELS) : []

  // 卖盘展示：价格从高到低（最接近中间价的一档在底部）→ 反转升序为标准降序。
  const asksDisplay = [...asksRaw].reverse()

  // 进度条基准：两侧最大数量（仅用于宽度，不回写业务数据）。
  let maxQuantity = 0
  for (const level of [...bidsRaw, ...asksRaw]) {
    const value = toChartNumber(level.quantity)
    if (value !== null && value > maxQuantity) {
      maxQuantity = value
    }
  }

  // 累计数量：按展示顺序做字符串累加，避免浮点。
  let askCumulative = '0'
  const askRows = asksDisplay.map((level) => {
    askCumulative = addDecimalStrings(askCumulative, level.quantity) ?? askCumulative
    return { level, cumulative: askCumulative }
  })
  let bidCumulative = '0'
  const bidRows = bidsRaw.map((level) => {
    bidCumulative = addDecimalStrings(bidCumulative, level.quantity) ?? bidCumulative
    return { level, cumulative: bidCumulative }
  })

  const bestBid = bidsRaw.length > 0 ? bidsRaw[0].price : null
  const bestAsk = asksRaw.length > 0 ? asksRaw[0].price : null
  const hasData = bidsRaw.length > 0 || asksRaw.length > 0

  // 中间行只做展示精度处理；未登记精度的交易对回退到原始精度。
  function formatMidPrice(value) {
    if (!value) {
      return EMPTY_PLACEHOLDER
    }
    return BOOK_PRICE_DECIMALS == null ? formatPrice(value) : formatBookPrice(value, BOOK_PRICE_DECIMALS)
  }

  let statusText = '连接中'
  if (loading) statusText = '加载中'
  else if (error) statusText = '行情不可用'
  else if (wsStatus === 'live') statusText = '实时'
  else if (wsStatus === 'connected') statusText = '已连接'
  else if (wsStatus === 'disconnected') statusText = '连接断开'

  return (
    <div className="orderbook">
      <div className="panel-head">
        外部市场盘口 · Binance
        <span className="hint">{statusText}</span>
      </div>

      <div className="ob-head">
        <span>价格 (USDT)</span>
        <span>数量 (BTC)</span>
        <span>累计</span>
      </div>

      {!hasData ? (
        <div className="ob-empty">
          {error ? `盘口不可用：${error}` : loading ? '盘口加载中…' : '暂无盘口数据'}
        </div>
      ) : (
        <>
          <div className="ob-side asks">
            {askRows.map(({ level, cumulative }) => (
              <div className="ob-row" key={`ask-${level.price}`}>
                <span
                  className="depth ask"
                  style={{ width: `${depthRatio(level.quantity, maxQuantity)}%` }}
                />
                <span className="price ask">{formatPrice(level.price)}</span>
                <span className="amount">{formatQuantity(level.quantity)}</span>
                <span className="total">{formatQuantity(cumulative)}</span>
              </div>
            ))}
          </div>

          <div className="ob-mid">
            <span className="price bid" title="买一（外部市场）">
              {formatMidPrice(bestBid)}
            </span>
            <span className="arrow">/</span>
            <span className="price ask" title="卖一（外部市场）">
              {formatMidPrice(bestAsk)}
            </span>
          </div>

          <div className="ob-side">
            {bidRows.map(({ level, cumulative }) => (
              <div className="ob-row" key={`bid-${level.price}`}>
                <span
                  className="depth bid"
                  style={{ width: `${depthRatio(level.quantity, maxQuantity)}%` }}
                />
                <span className="price bid">{formatPrice(level.price)}</span>
                <span className="amount">{formatQuantity(level.quantity)}</span>
                <span className="total">{formatQuantity(cumulative)}</span>
              </div>
            ))}
          </div>
        </>
      )}
    </div>
  )
}
