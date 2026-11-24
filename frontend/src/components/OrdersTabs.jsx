import { useCallback, useEffect, useState } from 'react'
import { cancelOrder, listOrders, listTrades } from '../api/trade.js'
import {
  EMPTY_PLACEHOLDER,
  decimalSign,
  formatDateTime,
  formatDateTimeMs,
  formatPrice,
  formatQuantity,
  subDecimalStrings,
} from '../utils/format.js'

// 轮询间隔：后端目前没有「我的订单成交/部分成交」私有推送，
// 订单与成交数据的新鲜度由 REST 轮询保证。
const POLL_INTERVAL_MS = 4000
const OPEN_STATUSES = 'NEW,PARTIALLY_FILLED'
const LIMIT = 100
const PRICE_DECIMALS = 2
const AMOUNT_DECIMALS = 8

const STATUS_TEXT = {
  NEW: '未成交',
  PARTIALLY_FILLED: '部分成交',
  FILLED: '已成交',
  CANCELED: '已撤销',
  EXPIRED: '已过期',
}

function statusClass(status) {
  const map = {
    NEW: 'open',
    PARTIALLY_FILLED: 'open',
    FILLED: 'filled',
    CANCELED: 'canceled',
    EXPIRED: 'expired',
  }
  return map[status] || ''
}

// 市价单在后端 price 为 "0"；限价单按价格精度展示。
function priceText(order) {
  if (!order || order.order_type === 'MARKET') {
    return '市价'
  }
  if (decimalSign(order.price) <= 0) {
    return '市价'
  }
  return formatPrice(order.price, { fractionDigits: PRICE_DECIMALS })
}

// 已成交量 = amount - remaining，纯字符串相减，不经过 Number。
function filledText(order) {
  if (!order) {
    return EMPTY_PLACEHOLDER
  }
  const filled = subDecimalStrings(order.amount, order.remaining)
  if (filled == null) {
    return EMPTY_PLACEHOLDER
  }
  return formatQuantity(filled, { fractionDigits: AMOUNT_DECIMALS })
}

function StatusChip({ status }) {
  return <span className={`status-chip ${statusClass(status)}`}>{STATUS_TEXT[status] || status || EMPTY_PLACEHOLDER}</span>
}

function OrdersTable({ orders, error, loading, emptyText, showCancel, cancellingId, onCancel }) {
  const rows = Array.isArray(orders) ? orders : []
  const colCount = showCancel ? 9 : 8

  return (
    <table className="grid">
      <thead>
        <tr>
          <th>时间</th>
          <th>订单号</th>
          <th>方向</th>
          <th>类型</th>
          <th className="num">价格</th>
          <th className="num">数量</th>
          <th className="num">已成交</th>
          <th>状态</th>
          {showCancel ? <th>操作</th> : null}
        </tr>
      </thead>
      <tbody>
        {rows.length === 0 ? (
          <tr>
            <td colSpan={colCount} className="empty-state">
              {error ? `加载失败：${error}` : loading ? '加载中…' : emptyText}
            </td>
          </tr>
        ) : (
          rows.map((order) => (
            <tr key={order.order_id}>
              <td>{formatDateTime(order.created_at)}</td>
              <td title={order.order_id}>{order.order_id}</td>
              <td className={order.side === 'BUY' ? 'side-buy' : 'side-sell'}>{order.side}</td>
              <td>{order.order_type}</td>
              <td className="num">{priceText(order)}</td>
              <td className="num">{formatQuantity(order.amount, { fractionDigits: AMOUNT_DECIMALS })}</td>
              <td className="num">{filledText(order)}</td>
              <td>
                <StatusChip status={order.status} />
              </td>
              {showCancel ? (
                <td>
                  <button
                    type="button"
                    className="btn btn-sm danger"
                    disabled={cancellingId === order.order_id}
                    onClick={() => onCancel(order.order_id)}
                  >
                    {cancellingId === order.order_id ? '撤销中…' : '撤单'}
                  </button>
                </td>
              ) : null}
            </tr>
          ))
        )}
      </tbody>
    </table>
  )
}

function TradesTable({ trades, error, loading }) {
  const rows = Array.isArray(trades) ? trades : []

  return (
    <table className="grid">
      <thead>
        <tr>
          <th>时间</th>
          <th>成交号</th>
          <th>订单号</th>
          <th>方向</th>
          <th className="num">价格</th>
          <th className="num">数量</th>
        </tr>
      </thead>
      <tbody>
        {rows.length === 0 ? (
          <tr>
            <td colSpan={6} className="empty-state">
              {error ? `加载失败：${error}` : loading ? '加载中…' : '暂无成交记录'}
            </td>
          </tr>
        ) : (
          rows.map((trade) => (
            <tr key={trade.trade_id}>
              {/* 成交时间戳是 Unix 毫秒，与订单 created_at（RFC3339）不同格式 */}
              <td>{formatDateTimeMs(trade.timestamp)}</td>
              <td title={trade.trade_id}>{trade.trade_id}</td>
              <td title={trade.order_id}>{trade.order_id}</td>
              <td className={trade.side === 'BUY' ? 'side-buy' : 'side-sell'}>{trade.side}</td>
              <td className="num">{formatPrice(trade.price, { fractionDigits: PRICE_DECIMALS })}</td>
              <td className="num">{formatQuantity(trade.quantity, { fractionDigits: AMOUNT_DECIMALS })}</td>
            </tr>
          ))
        )}
      </tbody>
    </table>
  )
}

export default function OrdersTabs({ refreshKey = 0, onTradeChanged }) {
  const [tab, setTab] = useState('open')

  const [openOrders, setOpenOrders] = useState(null)
  const [openError, setOpenError] = useState('')

  const [historyOrders, setHistoryOrders] = useState(null)
  const [historyError, setHistoryError] = useState('')

  const [trades, setTrades] = useState(null)
  const [tradesError, setTradesError] = useState('')

  const [cancellingId, setCancellingId] = useState('')
  const [actionError, setActionError] = useState('')
  const [actionOk, setActionOk] = useState('')

  // 当前委托：始终轮询，用于 Tab 计数与「当前委托」列表。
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
        const response = await listOrders({ status: OPEN_STATUSES, limit: LIMIT }, { signal: controller.signal })
        if (cancelled) return
        setOpenOrders(Array.isArray(response?.orders) ? response.orders : [])
        setOpenError('')
      } catch (err) {
        if (err && err.name === 'AbortError') return
        if (!cancelled) {
          setOpenError(err && err.message ? err.message : '查询当前委托失败')
        }
      } finally {
        inFlight = false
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

  // 历史订单：仅在切到该 Tab 时轮询，避免无意义的请求。
  useEffect(() => {
    if (tab !== 'history') {
      return undefined
    }
    let cancelled = false
    const controller = new AbortController()
    let inFlight = false

    async function load() {
      if (inFlight) {
        return
      }
      inFlight = true
      try {
        const response = await listOrders({ limit: LIMIT }, { signal: controller.signal })
        if (cancelled) return
        setHistoryOrders(Array.isArray(response?.orders) ? response.orders : [])
        setHistoryError('')
      } catch (err) {
        if (err && err.name === 'AbortError') return
        if (!cancelled) {
          setHistoryError(err && err.message ? err.message : '查询历史订单失败')
        }
      } finally {
        inFlight = false
      }
    }

    load()
    const timer = setInterval(load, POLL_INTERVAL_MS)
    return () => {
      cancelled = true
      controller.abort()
      clearInterval(timer)
    }
  }, [tab, refreshKey])

  // 成交记录：仅在切到该 Tab 时轮询。
  useEffect(() => {
    if (tab !== 'trades') {
      return undefined
    }
    let cancelled = false
    const controller = new AbortController()
    let inFlight = false

    async function load() {
      if (inFlight) {
        return
      }
      inFlight = true
      try {
        const response = await listTrades({ limit: LIMIT }, { signal: controller.signal })
        if (cancelled) return
        setTrades(Array.isArray(response?.trades) ? response.trades : [])
        setTradesError('')
      } catch (err) {
        if (err && err.name === 'AbortError') return
        if (!cancelled) {
          setTradesError(err && err.message ? err.message : '查询成交记录失败')
        }
      } finally {
        inFlight = false
      }
    }

    load()
    const timer = setInterval(load, POLL_INTERVAL_MS)
    return () => {
      cancelled = true
      controller.abort()
      clearInterval(timer)
    }
  }, [tab, refreshKey])

  const handleCancel = useCallback(
    async (orderId) => {
      if (!orderId || cancellingId) {
        return
      }
      setCancellingId(orderId)
      setActionError('')
      setActionOk('')
      try {
        await cancelOrder(orderId)
        setActionOk(`订单 ${orderId} 已撤销`)
        // 通知父级刷新余额、当前委托与历史订单。
        if (typeof onTradeChanged === 'function') {
          onTradeChanged()
        }
      } catch (err) {
        if (err && err.name === 'AbortError') return
        // 400 业务错误保留后端原文（例如订单已成交、订单不存在）。
        setActionError(err && err.message ? err.message : '撤单失败')
      } finally {
        setCancellingId('')
      }
    },
    [cancellingId, onTradeChanged]
  )

  const tabs = [
    { key: 'open', label: `当前委托 (${Array.isArray(openOrders) ? openOrders.length : 0})` },
    { key: 'history', label: '历史订单' },
    { key: 'trades', label: '成交记录' },
  ]

  return (
    <div className="orders-panel">
      <div className="panel-head" style={{ padding: 0, paddingLeft: 6 }}>
        <div className="tabs">
          {tabs.map((item) => (
            <button
              key={item.key}
              type="button"
              className={`tab${tab === item.key ? ' active' : ''}`}
              onClick={() => {
                setTab(item.key)
                setActionError('')
                setActionOk('')
              }}
            >
              {item.label}
            </button>
          ))}
        </div>
        <span
          className="hint"
          style={{ paddingRight: 12 }}
          title={actionError ? `撤单失败：${actionError}` : actionOk || '真实数据 · 每 4s 自动刷新'}
        >
          {actionError ? `撤单失败：${actionError}` : actionOk || '真实数据 · 每 4s 自动刷新'}
        </span>
      </div>
      <div className="orders-body">
        {tab === 'open' ? (
          <OrdersTable
            orders={openOrders}
            error={openError}
            loading={openOrders === null}
            emptyText="暂无当前委托"
            showCancel
            cancellingId={cancellingId}
            onCancel={handleCancel}
          />
        ) : null}
        {tab === 'history' ? (
          <OrdersTable
            orders={historyOrders}
            error={historyError}
            loading={historyOrders === null}
            emptyText="暂无历史订单"
            showCancel={false}
          />
        ) : null}
        {tab === 'trades' ? (
          <TradesTable trades={trades} error={tradesError} loading={trades === null} />
        ) : null}
      </div>
    </div>
  )
}
