import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { getTicker, getBookTicker } from '../api/market.js'
import { createOrder, getBalances, newClientOrderID, TRADE_SYMBOL, toMarketSymbol } from '../api/trade.js'
import { marketWS } from '../marketws/client.js'
import {
  countFractionDigits,
  decimalSign,
  compareDecimal,
  divDecimalStringByInt,
  divDecimalStrings,
  formatAmount,
  formatDecimal,
  formatPrice,
  mulDecimalStrings,
  normalizeDecimal,
  truncateDecimalString,
  EMPTY_PLACEHOLDER,
} from '../utils/format.js'

// 交易所用交易对固定为 BTC/USDT（不扩大交易对范围）。
const MARKET_SYMBOL = toMarketSymbol(TRADE_SYMBOL)
const TICKER_CHANNEL = `ticker@${MARKET_SYMBOL}`
const BOOK_CHANNEL = `bookTicker@${MARKET_SYMBOL}`

// 与后端 money.PriceScale / money.BTCScale 对齐的前端校验位数。
const PRICE_DECIMALS = 2
const AMOUNT_DECIMALS = 8
const QUOTE_ASSET = 'USDT'
const BASE_ASSET = 'BTC'

const PERCENTS = [25, 50, 75, 100]

const ORDER_STATUS_TEXT = {
  NEW: '已挂单，等待成交',
  PARTIALLY_FILLED: '部分成交',
  FILLED: '已全部成交',
  CANCELED: '已撤销',
  EXPIRED: '已过期',
}

// 正数且小数位不超过上限（价格 2 位、数量 8 位）。全程字符串判断。
function isPositiveDecimalWithin(value, maxDigits) {
  if (typeof value !== 'string') {
    return false
  }
  const normalized = normalizeDecimal(value)
  if (normalized == null || decimalSign(normalized) <= 0) {
    return false
  }
  const digits = countFractionDigits(normalized)
  return digits != null && digits <= maxDigits
}

// 外部参考价 -> 输入框可用的纯十进制文本（价格精度 0.01，不带千位分隔符）。
function toPriceInput(value) {
  return formatDecimal(value, { fractionDigits: PRICE_DECIMALS, group: false, placeholder: '' })
}

function balanceText(balance, digits) {
  if (!balance) {
    return EMPTY_PLACEHOLDER
  }
  return formatDecimal(balance.available, { fractionDigits: digits, fixed: true })
}

export default function OrderPanel({ refreshKey = 0, onTradeChanged }) {
  const [side, setSide] = useState('buy')
  const [priceInput, setPriceInput] = useState('')
  const [amountInput, setAmountInput] = useState('')
  const [bestBid, setBestBid] = useState(null)
  const [bestAsk, setBestAsk] = useState(null)
  const [balances, setBalances] = useState({ USDT: null, BTC: null })
  const [balanceError, setBalanceError] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const [submitError, setSubmitError] = useState('')
  const [submitOk, setSubmitOk] = useState('')
  const [hint, setHint] = useState('')

  // 默认价格只在首次拿到真实参考价时填充一次，之后不覆盖用户输入。
  const filledRef = useRef(false)

  const acceptTicker = useCallback((data) => {
    if (!data || filledRef.current) {
      return
    }
    if (data.last_price) {
      setPriceInput(toPriceInput(data.last_price))
      filledRef.current = true
    }
  }, [])

  const onTicker = useCallback(
    (message) => {
      if (message.type !== 'ticker') {
        return
      }
      acceptTicker(message.data)
    },
    [acceptTicker]
  )

  const onBookTicker = useCallback((message) => {
    if (message.type !== 'bookTicker') {
      return
    }
    if (message.data) {
      setBestBid(message.data.bid_price ?? null)
      setBestAsk(message.data.ask_price ?? null)
    }
  }, [])

  // 外部行情：仅用于填充参考价 / 展示买一卖一，不参与内部撮合与资金计算。
  useEffect(() => {
    let cancelled = false
    const controller = new AbortController()

    getTicker(MARKET_SYMBOL, { signal: controller.signal })
      .then((data) => {
        if (!cancelled) acceptTicker(data)
      })
      .catch((err) => {
        if (err && err.name === 'AbortError') return
      })

    getBookTicker(MARKET_SYMBOL, { signal: controller.signal })
      .then((data) => {
        if (!cancelled && data) {
          setBestBid(data.bid_price ?? null)
          setBestAsk(data.ask_price ?? null)
        }
      })
      .catch((err) => {
        if (err && err.name === 'AbortError') return
      })

    marketWS.subscribe(TICKER_CHANNEL, onTicker)
    marketWS.subscribe(BOOK_CHANNEL, onBookTicker)
    marketWS.connect().catch(() => {
      /* 重连由管理器负责 */
    })

    return () => {
      cancelled = true
      controller.abort()
      marketWS.unsubscribe(TICKER_CHANNEL, onTicker)
      marketWS.unsubscribe(BOOK_CHANNEL, onBookTicker)
    }
  }, [acceptTicker, onTicker, onBookTicker])

  // 真实余额：挂载时加载，交易事件（下单/撤单/私有推送）后按 refreshKey 重新加载。
  useEffect(() => {
    let cancelled = false
    const controller = new AbortController()

    async function load() {
      try {
        const result = await getBalances([QUOTE_ASSET, BASE_ASSET], { signal: controller.signal })
        if (cancelled) return
        setBalances({ USDT: result.USDT ?? null, BTC: result.BTC ?? null })
        setBalanceError('')
      } catch (err) {
        if (err && err.name === 'AbortError') return
        if (!cancelled) {
          setBalanceError(err && err.message ? err.message : '余额加载失败')
        }
      }
    }

    load()
    return () => {
      cancelled = true
      controller.abort()
    }
  }, [refreshKey])

  const usdt = balances.USDT
  const btc = balances.BTC

  const priceValid = isPositiveDecimalWithin(priceInput, PRICE_DECIMALS)
  const amountValid = isPositiveDecimalWithin(amountInput, AMOUNT_DECIMALS)

  // 预估冻结金额 = 价格 × 数量，纯字符串乘法（价格 2 位 × 数量 8 位 = 10 位 USDT）。
  const notional = useMemo(() => {
    if (!priceValid || !amountValid) {
      return null
    }
    return mulDecimalStrings(priceInput, amountInput)
  }, [priceValid, amountValid, priceInput, amountInput])

  const availableText = side === 'buy' ? balanceText(usdt, 2) : balanceText(btc, AMOUNT_DECIMALS)
  const availableUnit = side === 'buy' ? QUOTE_ASSET : BASE_ASSET

  // 资金是否足够：BUY 比较「价格 × 数量」与可用 USDT；SELL 比较数量与可用 BTC。
  const insufficient = useMemo(() => {
    if (side === 'buy') {
      if (notional == null || !usdt) return false
      return compareDecimal(notional, usdt.available) > 0
    }
    if (!amountValid || !btc) return false
    return compareDecimal(amountInput, btc.available) > 0
  }, [side, notional, usdt, btc, amountValid, amountInput])

  const canSubmit =
    priceValid && amountValid && !insufficient && !submitting && !!(side === 'buy' ? usdt : btc)

  function applyPercent(percent) {
    setHint('')
    const available = side === 'buy' ? usdt?.available : btc?.available
    if (available == null) {
      setHint('余额尚未加载完成')
      return
    }
    if (side === 'buy' && !priceValid) {
      setHint('请先填写有效价格（最多 2 位小数）')
      return
    }

    const normalizedAvailable = normalizeDecimal(available)
    const normalizedPrice = normalizeDecimal(priceInput)
    if (normalizedAvailable == null) {
      setHint('余额格式异常')
      return
    }

    // 数量 = 可用 × 百分比 ÷ 100（BUY 还要再除以价格），一律向零截断到 8 位。
    const scaled = mulDecimalStrings(normalizedAvailable, String(percent))
    const quantity =
      side === 'buy'
        ? divDecimalStrings(scaled, mulDecimalStrings(normalizedPrice, '100'), {
            fractionDigits: AMOUNT_DECIMALS,
          })
        : divDecimalStringByInt(scaled, 100, { fractionDigits: AMOUNT_DECIMALS })

    if (quantity == null) {
      setHint('仓位计算失败')
      return
    }
    const truncated = truncateDecimalString(quantity, AMOUNT_DECIMALS)
    if (truncated == null) {
      setHint('仓位计算失败')
      return
    }
    setAmountInput(truncated)
    if (decimalSign(truncated) <= 0) {
      setHint('可用余额不足，无法按该比例下单')
    }
  }

  function fillWith(value) {
    if (!value) return
    setPriceInput(toPriceInput(value))
  }

  async function handleSubmit(event) {
    event.preventDefault()
    if (!canSubmit) {
      return
    }
    setSubmitting(true)
    setSubmitError('')
    setSubmitOk('')
    setHint('')
    try {
      const response = await createOrder({
        symbol: TRADE_SYMBOL,
        side: side === 'buy' ? 'BUY' : 'SELL',
        orderType: 'LIMIT',
        timeInForce: 'GTC',
        price: normalizeDecimal(priceInput),
        amount: normalizeDecimal(amountInput),
        clientOrderId: newClientOrderID(),
      })
      const statusText = ORDER_STATUS_TEXT[response?.status] || response?.status || '已提交'
      setSubmitOk(`订单已提交 ${response?.order_id || ''} · ${statusText}`)
      // 通知父级刷新余额与订单列表（成交结果仍以 REST 轮询为准）。
      if (typeof onTradeChanged === 'function') {
        onTradeChanged()
      }
    } catch (err) {
      // 400 业务错误保留后端原文；401 已由 API 层清理会话。
      setSubmitError(err && err.message ? err.message : '下单失败')
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <div className="panel">
      <div className="panel-head">
        {TRADE_SYMBOL} 买卖面板
        <span className="hint">真实下单 · 内部撮合</span>
      </div>
      <form className="trade-panel" onSubmit={handleSubmit}>
        <div className="side-switch">
          <button
            type="button"
            className={`side-btn buy${side === 'buy' ? ' active' : ''}`}
            onClick={() => setSide('buy')}
          >
            买入
          </button>
          <button
            type="button"
            className={`side-btn sell${side === 'sell' ? ' active' : ''}`}
            onClick={() => setSide('sell')}
          >
            卖出
          </button>
        </div>

        <div className="order-type-row">
          <button type="button" className="type-btn active" disabled>
            LIMIT
          </button>
          <button type="button" className="type-btn" disabled title="后续批次实现">
            MARKET
          </button>
          <button type="button" className="type-btn" disabled title="后续批次实现">
            IOC
          </button>
          <button type="button" className="type-btn" disabled title="后续批次实现">
            FOK
          </button>
          <button type="button" className="type-btn" disabled title="后续批次实现">
            GTD
          </button>
        </div>
        <p className="order-note">本阶段仅支持 BTC/USDT 的 LIMIT + GTC（其他类型未实现，不可用）。</p>

        <div className="field">
          <div className="field-label">
            <span>
              价格 <span className="tag-ref">外部参考价</span>
            </span>
            <span className="mono">
              <button
                type="button"
                className="price-quick"
                onClick={() => fillWith(bestBid)}
                title="点击填入外部买一价"
              >
                买一 {bestBid ? formatPrice(bestBid, { fractionDigits: PRICE_DECIMALS }) : EMPTY_PLACEHOLDER}
              </button>
              <span> / </span>
              <button
                type="button"
                className="price-quick"
                onClick={() => fillWith(bestAsk)}
                title="点击填入外部卖一价"
              >
                卖一 {bestAsk ? formatPrice(bestAsk, { fractionDigits: PRICE_DECIMALS }) : EMPTY_PLACEHOLDER}
              </button>
            </span>
          </div>
          <div className="field-input">
            <input
              value={priceInput}
              onChange={(e) => setPriceInput(e.target.value.trim())}
              inputMode="decimal"
              aria-label="价格"
              placeholder="0.00"
            />
            <span className="field-unit">{QUOTE_ASSET}</span>
          </div>
          {priceInput !== '' && !priceValid ? (
            <span className="field-error">价格必须大于 0，且最多 2 位小数（价格精度 0.01）</span>
          ) : null}
        </div>

        <div className="field">
          <div className="field-label">
            <span>数量</span>
          </div>
          <div className="field-input">
            <input
              value={amountInput}
              onChange={(e) => setAmountInput(e.target.value.trim())}
              inputMode="decimal"
              aria-label="数量"
              placeholder="0.00000000"
            />
            <span className="field-unit">{BASE_ASSET}</span>
          </div>
          {amountInput !== '' && !amountValid ? (
            <span className="field-error">数量必须大于 0，且最多 8 位小数（数量精度 1e-8）</span>
          ) : null}
        </div>

        <div className="percent-row">
          {PERCENTS.map((p) => (
            <button key={p} type="button" className="percent-btn" onClick={() => applyPercent(p)}>
              {p}%
            </button>
          ))}
        </div>

        <div className="order-summary">
          <div className="row">
            <span>可用</span>
            <span className="v">
              {availableText} {availableUnit}
            </span>
          </div>
          <div className="row">
            <span>预估金额</span>
            <span className="v">
              {notional == null ? EMPTY_PLACEHOLDER : `${formatAmount(notional, { fractionDigits: 2, fixed: true })} ${QUOTE_ASSET}`}
            </span>
          </div>
        </div>

        {insufficient ? (
          <div className="order-msg error">
            {side === 'buy' ? `${QUOTE_ASSET} 可用余额不足，无法冻结该订单` : `${BASE_ASSET} 可用余额不足`}
          </div>
        ) : null}
        {hint ? <div className="order-msg error">{hint}</div> : null}
        {balanceError ? <div className="order-msg error">余额加载失败：{balanceError}</div> : null}
        {submitError ? <div className="order-msg error">下单失败：{submitError}</div> : null}
        {submitOk ? <div className="order-msg ok">{submitOk}</div> : null}

        <button type="submit" className={`submit-btn ${side}`} disabled={!canSubmit}>
          {submitting ? '提交中…' : side === 'buy' ? `买入 ${BASE_ASSET}` : `卖出 ${BASE_ASSET}`}
        </button>

        <div className="avail-line">
          <span>撮合说明</span>
          <span className="v">成交结果以项目 Engine 为准</span>
        </div>
        <p className="order-note">
          价格框默认值来自 Binance 外部行情，仅作参考。FELIX 只在本项目内部订单簿撮合：
          下单成功不等于成交，没有对手方时订单会挂单等待。
        </p>
      </form>
    </div>
  )
}
