import { useCallback, useEffect, useState } from 'react'
import { getAggTrades } from '../api/market.js'
import { marketWS } from '../marketws/client.js'
import {
  formatPrice,
  formatQuantity,
  timestampMs,
  EMPTY_PLACEHOLDER,
} from '../utils/format.js'

const SYMBOL = 'BTCUSDT'
const CHANNEL = `aggTrade@${SYMBOL}`
const MAX_ROWS = 30

// 合并成交：按 aggTradeId 去重，按 id 从新到旧排序，最多保留 MAX_ROWS 条。
// id 为 Binance aggTradeId（整数），比较 id 不涉及价格/数量精度。
function mergeTrades(prev, incomingList) {
  const map = new Map()
  for (const trade of prev) {
    map.set(trade.id, trade)
  }
  for (const trade of incomingList) {
    if (trade && typeof trade.id === 'number') {
      map.set(trade.id, trade)
    }
  }
  const merged = Array.from(map.values())
  merged.sort((a, b) => b.id - a.id)
  return merged.slice(0, MAX_ROWS)
}

// 成交时间展示：使用后端返回的 trade_time（不伪造本地当前时间）。
function formatTradeTime(iso) {
  const ms = timestampMs(iso)
  if (ms === null) {
    return EMPTY_PLACEHOLDER
  }
  return new Date(ms).toLocaleTimeString('en-GB', { hour12: false })
}

export default function RecentTrades() {
  const [trades, setTrades] = useState([])
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [wsStatus, setWsStatus] = useState('connecting')

  const onAggTrade = useCallback((message) => {
    if (message.type !== 'agg_trade') {
      return
    }
    setWsStatus('live')
    const data = message.data
    // 订阅快照 data 为数组，实时推送 data 为单条对象，二者都要兼容。
    const list = Array.isArray(data) ? data : data ? [data] : []
    if (list.length === 0) {
      return
    }
    setTrades((prev) => mergeTrades(prev, list))
    setError('')
    setLoading(false)
  }, [])

  useEffect(() => {
    let cancelled = false
    const controller = new AbortController()

    async function loadInitial() {
      try {
        const data = await getAggTrades(SYMBOL, MAX_ROWS, { signal: controller.signal })
        if (!cancelled) {
          // 与可能先到的 WS 实时成交合并：按 id 去重排序，REST 旧数据不会覆盖更新的 WS 成交。
          setTrades((prev) => mergeTrades(prev, Array.isArray(data) ? data : []))
          setError('')
          setLoading(false)
        }
      } catch (err) {
        if (err && err.name === 'AbortError') {
          return
        }
        if (!cancelled) {
          setError(err && err.message ? err.message : '成交加载失败')
          setLoading(false)
        }
      }
    }

    loadInitial()

    marketWS.subscribe(CHANNEL, onAggTrade)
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
      marketWS.unsubscribe(CHANNEL, onAggTrade)
    }
  }, [onAggTrade])

  let statusText = ''
  if (error) statusText = '行情不可用'
  else if (wsStatus === 'live') statusText = '实时'
  else if (wsStatus === 'connected') statusText = '已连接'
  else if (wsStatus === 'disconnected') statusText = '连接断开'

  return (
    <div className="panel trades-panel">
      <div className="panel-head">
        外部市场成交 · Binance
        <span className="hint">{`BTC/USDT${statusText ? ` · ${statusText}` : ''}`}</span>
      </div>
      <div className="trade-row" style={{ color: 'var(--muted)', padding: '5px 12px', fontSize: 11 }}>
        <span>价格</span>
        <span className="qty">数量</span>
        <span className="time">时间</span>
      </div>
      <div className="trades-list">
        {trades.length === 0 ? (
          <div className="ob-empty">
            {error ? `成交不可用：${error}` : loading ? '成交加载中…' : '暂无成交数据'}
          </div>
        ) : (
          trades.map((trade) => (
            <div className="trade-row" key={trade.id}>
              <span className={`price ${trade.side === 'sell' ? 'sell' : 'buy'}`}>
                {formatPrice(trade.price)}
              </span>
              <span className="qty">{formatQuantity(trade.quantity)}</span>
              <span className="time">{formatTradeTime(trade.trade_time)}</span>
            </div>
          ))
        )}
      </div>
    </div>
  )
}
