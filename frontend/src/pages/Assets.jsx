import { useEffect, useState } from 'react'
import { getBalances, getLedger } from '../api/trade.js'
import {
  EMPTY_PLACEHOLDER,
  decimalSign,
  formatDateTime,
  formatDecimal,
} from '../utils/format.js'

// 展示精度（产品规则）：
//   - USDT：内部精度 1e-10，页面上持仓/余额按 2 位小数展示；
//   - BTC ：内部精度 1e-8，按 8 位小数展示。
// 后端已经把定点单位格式化成十进制字符串，这里只做展示层截位，不参与任何计算。
const QUOTE_ASSET = 'USDT'
const BASE_ASSET = 'BTC'
// ETH 只作为链上充值记账资产展示（内部精度 1e-8），不参与任何交易对。
const ETH_ASSET = 'ETH'
const QUOTE_DIGITS = 2
const BASE_DIGITS = 8
const LEDGER_POLL_INTERVAL_MS = 10000

function holdingDigits(asset) {
  return asset === QUOTE_ASSET ? QUOTE_DIGITS : BASE_DIGITS
}

// 持仓/余额：固定小数位展示（USDT 2 位、BTC/ETH 8 位）。
function fmtHolding(value, asset) {
  if (value === null || value === undefined || value === '') {
    return EMPTY_PLACEHOLDER
  }
  return formatDecimal(value, { fractionDigits: holdingDigits(asset), fixed: true })
}

// 流水金额：保留完整精度（USDT 最多 10 位、BTC/ETH 最多 8 位），去掉尾随零，
// 避免 0.0000000001 USDT 这类小额变动被展示成 0。
function fmtLedger(value, asset) {
  if (value === null || value === undefined || value === '') {
    return EMPTY_PLACEHOLDER
  }
  return formatDecimal(value, { fractionDigits: asset === QUOTE_ASSET ? 10 : BASE_DIGITS })
}

// 正负号决定颜色：使用字符串符号判断，不经过 Number。
function amountClass(value) {
  const sign = decimalSign(value)
  if (sign > 0) return 'num up'
  if (sign < 0) return 'num down'
  return 'num'
}

function amountPrefix(value) {
  return decimalSign(value) > 0 ? '+' : ''
}

// 关联标识：把后端返回的各类业务 ID 汇总成一句可读说明。
function ledgerRefs(entry) {
  const refs = []
  if (entry.order_id) refs.push(`订单 ${entry.order_id}`)
  if (entry.trade_id) refs.push(`成交 ${entry.trade_id}`)
  if (entry.settlement_id) refs.push(`结算 ${entry.settlement_id}`)
  if (entry.release_id) refs.push(`释放 ${entry.release_id}`)
  return refs.join(' · ')
}

export default function Assets({ onNavigate }) {
  const [balances, setBalances] = useState({ USDT: null, BTC: null, ETH: null })
  const [ledgers, setLedgers] = useState(null)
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
        const [balanceMap, ledgerResponse] = await Promise.all([
          getBalances([QUOTE_ASSET, BASE_ASSET, ETH_ASSET], { signal: controller.signal }),
          getLedger({ signal: controller.signal }),
        ])
        if (cancelled) return
        setBalances({
          USDT: balanceMap.USDT ?? null,
          BTC: balanceMap.BTC ?? null,
          ETH: balanceMap.ETH ?? null,
        })
        setLedgers(Array.isArray(ledgerResponse?.ledgers) ? ledgerResponse.ledgers : [])
        setError('')
      } catch (err) {
        if (err && err.name === 'AbortError') return
        if (!cancelled) {
          setError(err && err.message ? err.message : '资产数据加载失败')
        }
      } finally {
        inFlight = false
      }
    }

    load()
    const timer = setInterval(load, LEDGER_POLL_INTERVAL_MS)
    return () => {
      cancelled = true
      controller.abort()
      clearInterval(timer)
    }
  }, [])

  const usdt = balances.USDT
  const btc = balances.BTC
  const eth = balances.ETH
  const loading = ledgers === null

  const assets = [
    { asset: QUOTE_ASSET, balance: usdt },
    { asset: BASE_ASSET, balance: btc },
    { asset: ETH_ASSET, balance: eth },
  ]

  return (
    <div className="page">
      <h1 className="page-title">资产</h1>
      <p className="page-sub">真实账户余额与资金流水（来自 FELIX 交易后端）。</p>

      {error ? <div className="asset-error">数据加载失败：{error}</div> : null}

      <div className="asset-cards">
        <div className="asset-card">
          <div className="label">USDT 可用</div>
          <div className="value">{loading && !usdt ? EMPTY_PLACEHOLDER : fmtHolding(usdt?.available, QUOTE_ASSET)}</div>
          <div className="sub">冻结 {fmtHolding(usdt?.frozen, QUOTE_ASSET)}</div>
        </div>
        <div className="asset-card">
          <div className="label">USDT 合计</div>
          <div className="value">{loading && !usdt ? EMPTY_PLACEHOLDER : fmtHolding(usdt?.total, QUOTE_ASSET)}</div>
          <div className="sub">可用 + 冻结</div>
        </div>
        <div className="asset-card">
          <div className="label">BTC 可用</div>
          <div className="value">{loading && !btc ? EMPTY_PLACEHOLDER : fmtHolding(btc?.available, BASE_ASSET)}</div>
          <div className="sub">冻结 {fmtHolding(btc?.frozen, BASE_ASSET)}</div>
        </div>
        <div className="asset-card">
          <div className="label">ETH 余额</div>
          <div className="value">{loading && !eth ? EMPTY_PLACEHOLDER : fmtHolding(eth?.available, ETH_ASSET)}</div>
          <div className="sub">冻结 {fmtHolding(eth?.frozen, ETH_ASSET)} · 合计 {fmtHolding(eth?.total, ETH_ASSET)}</div>
        </div>
      </div>

      <div className="asset-actions">
        <button type="button" className="btn primary" onClick={() => onNavigate?.('deposit')}>
          ETH 充值
        </button>
        <button type="button" className="btn" onClick={() => onNavigate?.('deposit')}>
          充值历史
        </button>
      </div>

      <div className="card" style={{ marginBottom: 18 }}>
        <div className="card-head">币种持仓</div>
        <div className="asset-table-wrap">
          <table className="grid">
            <thead>
              <tr>
                <th>资产</th>
                <th className="num">可用</th>
                <th className="num">冻结</th>
                <th className="num">合计</th>
              </tr>
            </thead>
            <tbody>
              {assets.map(({ asset, balance }) => (
                <tr key={asset}>
                  <td>{asset}</td>
                  <td className="num">{fmtHolding(balance?.available, asset)}</td>
                  <td className="num">{fmtHolding(balance?.frozen, asset)}</td>
                  <td className="num">{fmtHolding(balance?.total, asset)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div>

      <div className="card">
        <div className="card-head">资金流水</div>
        <div className="asset-table-wrap">
          <table className="grid">
            <thead>
              <tr>
                <th>时间</th>
                <th>类型</th>
                <th>资产</th>
                <th className="num">变动金额</th>
                <th className="num">余额快照</th>
                <th className="num">冻结快照</th>
                <th>关联</th>
                <th>备注</th>
              </tr>
            </thead>
            <tbody>
              {loading ? (
                <tr>
                  <td colSpan={8} className="asset-empty">
                    加载中…
                  </td>
                </tr>
              ) : ledgers.length === 0 ? (
                <tr>
                  <td colSpan={8} className="asset-empty">
                    暂无资金流水
                  </td>
                </tr>
              ) : (
                ledgers.map((entry, index) => {
                  const asset = entry.asset || ''
                  const refs = ledgerRefs(entry)
                  return (
                    <tr key={entry.id ?? entry.event_id ?? index}>
                      <td>{formatDateTime(entry.created_at)}</td>
                      <td>{entry.type || EMPTY_PLACEHOLDER}</td>
                      <td>{asset || EMPTY_PLACEHOLDER}</td>
                      <td className={amountClass(entry.amount)}>
                        {amountPrefix(entry.amount)}
                        {fmtLedger(entry.amount, asset)}
                      </td>
                      <td className="num">{fmtLedger(entry.balance, asset)}</td>
                      <td className="num">{fmtLedger(entry.frozen, asset)}</td>
                      <td title={refs}>{refs || EMPTY_PLACEHOLDER}</td>
                      <td>{entry.desc || EMPTY_PLACEHOLDER}</td>
                    </tr>
                  )
                })
              )}
            </tbody>
          </table>
        </div>
      </div>
    </div>
  )
}
