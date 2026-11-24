import { useCallback, useEffect, useRef, useState } from 'react'
import { getBalances } from '../api/trade.js'
import { listWallets } from '../api/wallet.js'
import { getChainConfig, withdrawalUnavailableMessage } from '../api/deposit.js'
import { createWithdrawal, listWithdrawals, WITHDRAWAL_REFRESH_INTERVAL_MS } from '../api/withdrawal.js'
import { etherscanTxUrl, SEPOLIA_CHAIN_ID, SEPOLIA_CHAIN_NAME } from '../utils/ethereum.js'
import { EMPTY_PLACEHOLDER } from '../utils/format.js'
import { parseETHAmount } from '../utils/ethAmount.js'
import {
  canUseMaxAvailable,
  formatETHAmount,
  maxAvailableAmount,
  parseETHUnits,
  resolveBalanceValues,
  resolveHistoryState,
  resolveWalletBindingState,
  resolveWithdrawalSubmitError,
  selectWithdrawalTarget,
  validateWithdrawalAmount,
} from '../utils/withdrawView.js'
import WalletConnect from '../components/WalletConnect.jsx'

const ETH_ASSET = 'ETH'

const PENDING_STATUSES = ['PENDING', 'BROADCAST', 'BROADCAST_UNKNOWN', 'CONFIRMING']

const STATUS_LABELS = Object.freeze({
  PENDING: '准备中（已冻结资金）',
  BROADCAST_UNKNOWN: '已提交，等待链上确认',
  BROADCAST: '已广播，等待上链',
  CONFIRMING: '链上确认中',
  COMPLETED: '提款成功，已入账',
  FAILED: '提款失败，资金已解冻',
})

function statusLabel(status) {
  const key = String(status || '').toUpperCase()
  return STATUS_LABELS[key] || `未知状态（${key || 'UNKNOWN'}）`
}

function statusClass(status) {
  const key = String(status || '').toUpperCase()
  if (key === 'COMPLETED') return 'deposit-status credited'
  if (key === 'FAILED') return 'deposit-status failed'
  return 'deposit-status pending'
}

function shortHash(hash) {
  if (!hash) return EMPTY_PLACEHOLDER
  return `${hash.slice(0, 10)}…${hash.slice(-8)}`
}

function shortAddress(address) {
  if (!address) return EMPTY_PLACEHOLDER
  return `${address.slice(0, 8)}…${address.slice(-6)}`
}

function newIdempotencyKey() {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID()
  }
  return `${Date.now()}-${Math.random().toString(16).slice(2)}`
}

export default function Withdraw({ active = true }) {
  const [wallet, setWallet] = useState({ address: '', chainId: null })
  const [boundWallets, setBoundWallets] = useState([])
  const [walletLoading, setWalletLoading] = useState(true)
  const [walletError, setWalletError] = useState('')

  const [amount, setAmount] = useState('')
  const [amountError, setAmountError] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const [message, setMessage] = useState('')
  const [submitError, setSubmitError] = useState('')

  const [ethBalance, setEthBalance] = useState({ available: null, frozen: null, total: null })
  const [balanceLoading, setBalanceLoading] = useState(false)
  const [balanceError, setBalanceError] = useState(null)

  const [config, setConfig] = useState({ status: 'loading', data: null, message: '' })
  const [items, setItems] = useState([])
  const [historyLoading, setHistoryLoading] = useState(true)
  const [historyError, setHistoryError] = useState(null)

  const idempotencyKeyRef = useRef(newIdempotencyKey())
  const [lastSubmitted, setLastSubmitted] = useState(null)

  const loadWallets = useCallback(async (signal) => {
    setWalletLoading(true)
    try {
      setBoundWallets(await listWallets({ signal }))
      setWalletError('')
    } catch (error) {
      if (error?.name !== 'AbortError') setWalletError(error?.message || '钱包绑定状态加载失败')
    } finally {
      setWalletLoading(false)
    }
  }, [])

  const loadBalances = useCallback(async (signal) => {
    setBalanceLoading(true)
    setBalanceError(null)
    try {
      const map = await getBalances([ETH_ASSET], { signal })
      const b = map?.ETH
      setEthBalance({
        available: b?.available ?? null,
        frozen: b?.frozen ?? null,
        total: b?.total ?? null,
      })
    } catch (error) {
      if (error?.name !== 'AbortError') {
        setBalanceError(error?.message || 'ETH 余额加载失败')
        setEthBalance({ available: null, frozen: null, total: null })
      }
    } finally {
      setBalanceLoading(false)
    }
  }, [])

  const retryBalances = useCallback(() => {
    const controller = new AbortController()
    loadBalances(controller.signal)
  }, [loadBalances])

  const loadHistory = useCallback(async ({ signal, background = false } = {}) => {
    if (!background) {
      setHistoryLoading(true)
      setHistoryError(null)
    }
    try {
      setItems(await listWithdrawals({ signal }))
      setHistoryError(null)
    } catch (error) {
      if (error?.name !== 'AbortError') {
        setHistoryError(error?.message || '提款记录加载失败')
      }
    } finally {
      if (!background) setHistoryLoading(false)
    }
  }, [])

  const retryHistory = useCallback(() => {
    const controller = new AbortController()
    loadHistory({ signal: controller.signal })
  }, [loadHistory])

  const loadConfig = useCallback(async (signal) => {
    try {
      const data = await getChainConfig({ signal })
      setConfig({ status: 'ready', data, message: '' })
    } catch (error) {
      if (error?.name === 'AbortError') return
      setConfig({ status: 'failed', data: null, message: error?.message || '提款配置加载失败' })
    }
  }, [])

  useEffect(() => {
    if (!active) return undefined
    const controller = new AbortController()
    loadWallets(controller.signal)
    loadBalances(controller.signal)
    loadHistory({ signal: controller.signal })
    loadConfig(controller.signal)
    return () => controller.abort()
  }, [active, loadWallets, loadBalances, loadHistory, loadConfig])

  // 有处理中的提款时后台轮询，直到终态
  useEffect(() => {
    if (!active) return undefined
    const hasPending = items.some((item) => PENDING_STATUSES.includes(String(item.status || '').toUpperCase()))
    if (!hasPending) return undefined
    const controller = new AbortController()
    const timer = setInterval(() => {
      loadHistory({ signal: controller.signal, background: true })
      loadBalances(controller.signal)
    }, WITHDRAWAL_REFRESH_INTERVAL_MS)
    return () => {
      controller.abort()
      clearInterval(timer)
    }
  }, [active, items, loadHistory, loadBalances])

  const configured = Boolean(config.data?.configured && config.data?.receiveAddress)
  // 提款服务是否真正可用：与「收款地址是否配置」分开，避免私钥问题被误报成地址缺失。
  const withdrawalEnabled = config.data?.withdrawalEnabled !== false
  const withdrawalBlockedMessage = config.data ? withdrawalUnavailableMessage(config.data) : ''

  // 提款目标地址始终取自后端当前登录用户已绑定的 Sepolia 钱包记录，不随 MetaMask 连接状态而变。
  // 平台固定资金钱包（config.data.receiveAddress）绝不作为提款目标，即使数据库中残留旧绑定也会被跳过。
  const sepoliaWallets = boundWallets.filter((item) => item.chain_id === SEPOLIA_CHAIN_ID)
  const boundAddress = selectWithdrawalTarget(sepoliaWallets, {
    chainId: SEPOLIA_CHAIN_ID,
    platformAddress: config.data?.receiveAddress || '',
  })
  const metamaskConnected = Boolean(wallet.address)

  const availableUnits = parseETHUnits(ethBalance.available)

  async function handleSubmit() {
    setAmountError('')
    setSubmitError('')
    setMessage('')
    const validation = validateWithdrawalAmount(amount)
    if (validation) {
      setAmountError(validation)
      return
    }
    const parsed = parseETHAmount(amount)
    if (!parsed) {
      setAmountError('金额无法精确表示为 ETH 内部精度')
      return
    }
    if (config.status === 'error') {
      setSubmitError(config.message || '读取后端提款配置失败')
      return
    }
    // 提款目标由后端数据库绑定记录决定；MetaMask 连接地址不参与提款目标选择，也不作为提交门槛。
    const block = resolveWithdrawalSubmitError({
      configured,
      withdrawalEnabled,
      withdrawalDisabledReason: withdrawalBlockedMessage,
      boundAddress,
      units: parsed.units,
      availableUnits,
    })
    if (block) {
      setSubmitError(block)
      return
    }
    setSubmitting(true)
    try {
      const submittedAmount = amount.trim()
      const row = await createWithdrawal({ amount: submittedAmount, idempotencyKey: idempotencyKeyRef.current })
      setMessage(`提款已提交：${row?.withdrawal_id || ''}`)
      // 记录本次提交，用于在页面展示发送方 / 接收方 / Tx Hash / 确认状态。
      setLastSubmitted({
        withdrawalId: row?.withdrawal_id || '',
        amount: submittedAmount,
        from: row?.from_address || config.data?.receiveAddress || '',
        to: row?.target_address || boundAddress,
      })
      setAmount('')
      idempotencyKeyRef.current = newIdempotencyKey()
      await loadHistory({ background: true })
      await loadBalances()
    } catch (error) {
      setSubmitError(error?.message || '提款提交失败')
    } finally {
      setSubmitting(false)
    }
  }

  function handleWalletChange(next) {
    setWallet({ address: next.address || '', chainId: next.chainId ?? null })
    setWalletError('')
  }

  const walletStatus = resolveWalletBindingState({
    boundAddress,
    metamaskAddress: wallet.address,
    walletLoading,
  })
  const showBoundAddress = Boolean(boundAddress)

  const balance = resolveBalanceValues({
    available: ethBalance.available,
    frozen: ethBalance.frozen,
    total: ethBalance.total,
    balanceLoading,
    balanceError,
  })

  const historyState = resolveHistoryState({
    historyLoading,
    historyError,
    items,
  })

  // 本次提交的提款记录（复用现有历史轮询数据，不单独再拉一次接口）。
  const submittedRow = lastSubmitted
    ? items.find((item) => item.withdrawal_id === lastSubmitted.withdrawalId) || null
    : null
  const confirmTarget = config.data?.confirmations ?? null

  return (
    <div className="page">
      <h1 className="page-title">ETH 提款</h1>
      <p className="page-sub">仅支持 Sepolia Testnet 原生 ETH 提款；到账以链上回执与后端结算状态为准。</p>

      {walletError ? <div className="asset-error">{walletError}</div> : null}

      <div className="asset-cards">
        <div className="asset-card">
          <div className="label">ETH 可用</div>
          <div className="value">{balance.available}</div>
          <div className="sub">可提交提款的余额</div>
        </div>
        <div className="asset-card">
          <div className="label">ETH 冻结</div>
          <div className="value">{balance.frozen}</div>
          <div className="sub">提款处理中资金</div>
        </div>
        <div className="asset-card">
          <div className="label">ETH 总额</div>
          <div className="value">{balance.total}</div>
          <div className="sub">可用余额 + 冻结余额</div>
        </div>
        <div className="asset-card">
          <div className="label">CEX 提款发送钱包</div>
          <div className="value mono" style={{ fontSize: 14 }}>{config.data?.receiveAddress || EMPTY_PLACEHOLDER}</div>
          <div className="sub">固定钱包签名广播，Gas 由 CEX 承担</div>
        </div>
      </div>

      {balanceError ? (
        <div className="order-msg error" style={{ marginBottom: 12 }}>
          {balanceError}
          <button
            type="button"
            className="btn btn-sm"
            style={{ marginLeft: 8 }}
            onClick={retryBalances}
          >
            重试
          </button>
        </div>
      ) : null}

      <section className="card deposit-panel" style={{ marginBottom: 18 }}>
        <div className="card-head">发起提款</div>
        <div className="deposit-panel-body">
          <div className="deposit-info-grid">
            <div>
              <span className="deposit-label">当前网络</span>
              <strong>{config.data?.networkName || SEPOLIA_CHAIN_NAME}</strong>
            </div>
            <div>
              <span className="deposit-label">Chain ID</span>
              <strong className="mono">{SEPOLIA_CHAIN_ID}</strong>
            </div>
            <div>
              <span className="deposit-label">提款服务</span>
              <strong>{withdrawalEnabled ? '已启用' : '未启用'}</strong>
            </div>
          </div>

          {withdrawalBlockedMessage ? <div className="order-msg error">{withdrawalBlockedMessage}</div> : null}

          <WalletConnect onChange={handleWalletChange} />

          <div className="bound-wallets">
            <div className="deposit-label">提款目标地址（只读，取自当前绑定钱包）</div>
            {walletLoading ? (
              <div className="deposit-muted">正在读取已绑定钱包…</div>
            ) : showBoundAddress ? (
              <>
                <div className="bound-wallet mono">{boundAddress}</div>
                <div className="deposit-muted">{walletStatus.text}</div>
                {!metamaskConnected && boundAddress ? (
                  <div className="deposit-muted">
                    已绑定地址将用作提款目标；提款由平台固定钱包签名广播，无需 MetaMask 签名。
                  </div>
                ) : null}
              </>
            ) : (
              <div className="deposit-muted">{walletStatus.text}</div>
            )}
            <div className="deposit-muted">
              目标地址只能来自当前登录账户已绑定的 Sepolia 钱包，无法手工输入或修改；MetaMask 连接地址不参与提款目标选择。
            </div>
          </div>

          <div className="field" style={{ marginTop: 16 }}>
            <div className="field-label">
              <span>提款数量</span>
              <span>最多 8 位小数</span>
            </div>
            <div className="field-input">
              <input
                id="withdraw-amount"
                value={amount}
                onChange={(event) => setAmount(event.target.value)}
                inputMode="decimal"
                autoComplete="off"
                spellCheck={false}
                placeholder="0.00000000"
                aria-label="提款数量"
                disabled={submitting}
              />
              <span className="field-unit">ETH</span>
            </div>
            <div className="deposit-muted">最多 8 位小数；上限为当前 ETH 可用余额；Gas 费用由 CEX 固定钱包承担。</div>
            <div style={{ marginTop: 10, display: 'flex', gap: 8 }}>
              <button
                type="button"
                className="btn"
                disabled={submitting || !canUseMaxAvailable({ balanceLoading, balanceError, available: ethBalance.available })}
                onClick={() => setAmount(maxAvailableAmount(ethBalance.available))}
              >
                最大可用
              </button>
              <button type="button" className="btn primary" disabled={submitting} onClick={handleSubmit}>
                {submitting ? '提交中…' : '提交提款'}
              </button>
            </div>
          </div>

          {amountError ? <div className="order-msg error">{amountError}</div> : null}
          {submitError ? <div className="order-msg error">{submitError}</div> : null}
          {message ? <div className="order-msg ok">{message}</div> : null}

          {lastSubmitted ? (
            <div className="bound-wallets" style={{ marginTop: 12 }}>
              <div className="deposit-label">本次提款</div>
              <div className="bound-wallet mono">{lastSubmitted.amount} ETH</div>
              <div className="deposit-muted">
                发送方：<span className="mono">{lastSubmitted.from || EMPTY_PLACEHOLDER}</span>
                （FELIX 平台固定钱包 Account 1，Gas 由该钱包承担）
              </div>
              <div className="deposit-muted">
                接收方：<span className="mono">{lastSubmitted.to || EMPTY_PLACEHOLDER}</span>
                （当前登录用户绑定的钱包 Account 2）
              </div>
              <div className="deposit-muted">
                网络：{SEPOLIA_CHAIN_NAME}（Chain ID {SEPOLIA_CHAIN_ID}）
              </div>
              <div className="deposit-muted">
                状态：<span className={statusClass(submittedRow?.status)}>
                  {submittedRow ? statusLabel(submittedRow.status) : '已提交，等待链上广播'}
                </span>
                （需等待 {confirmTarget ?? '—'} 个区块确认，确认完成后才结算入账）
              </div>
              <div className="deposit-muted">
                Tx Hash：
                {submittedRow?.tx_hash ? (
                  <a href={etherscanTxUrl(submittedRow.tx_hash)} target="_blank" rel="noreferrer">
                    {submittedRow.tx_hash}
                  </a>
                ) : (
                  '等待链上广播（MetaMask 返回的 Hash 不代表提款成功）'
                )}
              </div>
            </div>
          ) : null}
        </div>
      </section>

      <section className="card">
        <div className="card-head">提款历史</div>
        <div className="asset-table-wrap">
          <table className="grid">
            <thead>
              <tr>
                <th>时间</th>
                <th className="num">金额（ETH）</th>
                <th className="num">发送钱包</th>
                <th className="num">接收地址</th>
                <th className="num">交易 Hash</th>
                <th>状态</th>
                <th>Sepolia Etherscan</th>
              </tr>
            </thead>
            <tbody>
              {historyState === 'loading' ? (
                <tr><td colSpan={7} className="asset-empty">正在加载提款记录…</td></tr>
              ) : historyState === 'error' ? (
                <tr>
                  <td colSpan={7} className="asset-empty">
                    提款记录加载失败
                    <button type="button" className="btn btn-sm" onClick={retryHistory}>重试</button>
                  </td>
                </tr>
              ) : historyState === 'empty' ? (
                <tr><td colSpan={7} className="asset-empty">暂无提款记录</td></tr>
              ) : (
                items.map((row) => (
                  <tr key={row.withdrawal_id || row.id}>
                    <td>{new Date(row.created_at).toLocaleString()}</td>
                    <td className="num">{row.amount}</td>
                    <td className="num mono" title={row.from_address}>{shortAddress(row.from_address)}</td>
                    <td className="num mono" title={row.target_address}>{shortAddress(row.target_address)}</td>
                    <td className="num mono" title={row.tx_hash || ''}>{row.tx_hash ? shortHash(row.tx_hash) : EMPTY_PLACEHOLDER}</td>
                    <td><span className={statusClass(row.status)}>{statusLabel(row.status)}</span></td>
                    <td>
                      {row.tx_hash ? (
                        <a href={etherscanTxUrl(row.tx_hash)} target="_blank" rel="noreferrer">查看</a>
                      ) : (
                        EMPTY_PLACEHOLDER
                      )}
                    </td>
                  </tr>
                ))
              )}
            </tbody>
          </table>
        </div>
      </section>
    </div>
  )
}
