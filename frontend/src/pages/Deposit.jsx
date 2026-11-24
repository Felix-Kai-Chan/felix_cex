import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { bindWallet, createWalletChallenge, listWallets } from '../api/wallet.js'
import {
  DEPOSIT_REFRESH_INTERVAL_MS,
  depositStatusLabel,
  hasPendingDeposits,
  listDeposits,
  getChainConfig,
  chainConfigUsable,
  chainConfigUnavailableMessage,
} from '../api/deposit.js'
import WalletConnect from '../components/WalletConnect.jsx'
import {
  etherscanTxUrl,
  getInjectedProvider,
  isSepoliaChain,
  SEPOLIA_CHAIN_ID,
  SEPOLIA_CHAIN_NAME,
  personalSign,
  sendNativeETH,
} from '../utils/ethereum.js'
import { formatDateTime, EMPTY_PLACEHOLDER } from '../utils/format.js'
import { parseETHAmount, validateETHAmount } from '../utils/ethAmount.js'
import { isSameAddress, isWalletBoundToAccount } from '../utils/withdrawView.js'

const INITIAL_PAGE = 1

function shortHash(hash) {
  if (!hash) return EMPTY_PLACEHOLDER
  return `${hash.slice(0, 10)}…${hash.slice(-8)}`
}

function shortAddress(address) {
  if (!address) return EMPTY_PLACEHOLDER
  return `${address.slice(0, 8)}…${address.slice(-6)}`
}

function statusClass(status) {
  const value = String(status || '').toUpperCase()
  if (value === 'CREDITED') return 'deposit-status credited'
  if (value === 'REORGED' || value === 'FAILED' || value === 'PRECISION_UNSUPPORTED') return 'deposit-status failed'
  if (value === 'CONFIRMING' || value === 'DETECTED') return 'deposit-status pending'
  return 'deposit-status'
}

export default function Deposit({ active = true }) {
  const provider = useMemo(() => getInjectedProvider(), [])
  const [wallet, setWallet] = useState({ address: '', chainId: null })
  const [boundWallets, setBoundWallets] = useState([])
  const [walletLoading, setWalletLoading] = useState(true)
  const [walletError, setWalletError] = useState('')
  const [binding, setBinding] = useState(false)
  const [bindMessage, setBindMessage] = useState('')
  const [amount, setAmount] = useState('')
  const [amountError, setAmountError] = useState('')
  // 收款地址、链 ID、确认数只由后端公共接口提供，前端不再维护地址副本。
  const [configState, setConfigState] = useState({ status: 'loading', message: '', data: null })
  const [sending, setSending] = useState(false)
  const [sendMessage, setSendMessage] = useState('')
  const [sendError, setSendError] = useState('')
  const submittedTxRef = useRef('')
  const [deposits, setDeposits] = useState({ items: [], page: INITIAL_PAGE, limit: 20, total: 0 })
  const [historyLoading, setHistoryLoading] = useState(true)
  const [historyRefreshing, setHistoryRefreshing] = useState(false)
  const [historyError, setHistoryError] = useState('')

  const loadWallets = useCallback(async (signal) => {
    setWalletLoading(true)
    try {
      const wallets = await listWallets({ signal })
      setBoundWallets(wallets)
      setWalletError('')
    } catch (error) {
      if (error?.name !== 'AbortError') {
        setWalletError(error?.message || '钱包绑定状态加载失败')
      }
    } finally {
      setWalletLoading(false)
    }
  }, [])

  const loadHistory = useCallback(async ({ signal, background = false } = {}) => {
    if (background) setHistoryRefreshing(true)
    else setHistoryLoading(true)
    try {
      const result = await listDeposits({ page: deposits.page, limit: deposits.limit, signal })
      setDeposits(result)
      setHistoryError('')
    } catch (error) {
      if (error?.name !== 'AbortError') {
        setHistoryError(error?.message || '充值记录加载失败')
      }
    } finally {
      if (background) setHistoryRefreshing(false)
      else setHistoryLoading(false)
    }
  }, [deposits.page, deposits.limit])

  const loadConfig = useCallback(async (signal) => {
    setConfigState({ status: 'loading', message: '', data: null })
    try {
      const config = await getChainConfig({ signal })
      setConfigState({ status: 'ready', message: '', data: config })
    } catch (error) {
      if (error?.name === 'AbortError') {
        return
      }
      setConfigState({
        status: 'failed',
        message: error?.message || '加载充值配置失败，充值功能暂不可用',
        data: null,
      })
    }
  }, [])

  useEffect(() => {
    if (!active) return undefined
    const controller = new AbortController()
    loadWallets(controller.signal)
    loadHistory({ signal: controller.signal })
    loadConfig(controller.signal)
    return () => controller.abort()
  }, [active, loadWallets, loadHistory, loadConfig])

  useEffect(() => {
    if (!active || !hasPendingDeposits(deposits.items)) return undefined
    const controller = new AbortController()
    const timer = setInterval(() => {
      loadHistory({ signal: controller.signal, background: true })
    }, DEPOSIT_REFRESH_INTERVAL_MS)
    return () => {
      controller.abort()
      clearInterval(timer)
    }
  }, [active, deposits.items, loadHistory])

  const submittedCredited = useMemo(() => {
    const hash = submittedTxRef.current
    if (!hash) return null
    return deposits.items.find((item) => item.tx_hash === hash && String(item.status).toUpperCase() === 'CREDITED') || null
  }, [deposits.items])

  // 刚提交过交易但后端尚未扫描到时，即使列表暂时没有该记录也要继续低频率轮询，
  // 直到状态变为 CREDITED 或达到尝试上限后交给用户手动刷新。
  useEffect(() => {
    if (!active || !wallet.address || !submittedTxRef.current || submittedCredited) return undefined
    const controller = new AbortController()
    let attempts = 0
    const timer = setInterval(() => {
      attempts += 1
      if (attempts > 40) {
        clearInterval(timer)
        return
      }
      loadHistory({ signal: controller.signal, background: true })
    }, DEPOSIT_REFRESH_INTERVAL_MS)
    return () => {
      controller.abort()
      clearInterval(timer)
    }
  }, [active, wallet.address, deposits.items, loadHistory, submittedCredited])

  async function handleBind() {
    setWalletError('')
    setBindMessage('')
    if (!wallet.address) {
      setWalletError('请先连接 MetaMask')
      return
    }
    if (!isSepoliaChain(wallet.chainId)) {
      setWalletError('请先将 MetaMask 切换到 Sepolia Testnet')
      return
    }
    if (receiveAddress && isSameAddress(wallet.address, receiveAddress)) {
      setWalletError('平台资金钱包地址不能绑定到普通用户账户；请切换到自己的钱包后重试。')
      return
    }
    setBinding(true)
    try {
      const challenge = await createWalletChallenge({ address: wallet.address, chainId: SEPOLIA_CHAIN_ID })
      const signature = await personalSign(provider, challenge.message, wallet.address)
      await bindWallet({
        challengeId: challenge.challenge_id,
        address: wallet.address,
        signature,
        chainId: SEPOLIA_CHAIN_ID,
      })
      await loadWallets()
      setBindMessage('钱包绑定成功')
    } catch (error) {
      setWalletError(error?.message || '钱包绑定失败；challenge 可能已过期，请重新发起')
    } finally {
      setBinding(false)
    }
  }

  async function handleSend() {
    setAmountError('')
    setSendError('')
    setSendMessage('')
    const validation = validateETHAmount(amount)
    if (validation) {
      setAmountError(validation)
      return
    }
    const parsed = parseETHAmount(amount)
    if (!parsed) {
      setAmountError('金额无法精确表示为 ETH 内部精度')
      return
    }
    if (!sendEnabled) {
      setSendError(configUnavailableMessage || '充值功能暂不可用，请稍后再试。')
      return
    }
    if (!wallet.address) {
      setSendError('请先连接 MetaMask')
      return
    }
    if (!isSepoliaChain(wallet.chainId)) {
      setSendError('当前不是 Sepolia，不能发起充值')
      return
    }
    if (!isWalletBoundToAccount(boundWallets, {
      address: wallet.address,
      chainId: SEPOLIA_CHAIN_ID,
      platformAddress: receiveAddress,
    })) {
      setSendError('当前地址尚未绑定到此 FELIX 账户，请先完成签名绑定')
      return
    }
    setSending(true)
    try {
      const hash = await sendNativeETH(provider, {
        from: wallet.address,
        to: receiveAddress,
        valueWeiHex: parsed.weiHex,
      })
      setSubmittedTxRef(hash)
      setSendMessage(`交易已提交，等待链上扫描：${shortHash(hash)}`)
      setAmount('')
      await loadHistory({ background: true })
    } catch (error) {
      setSendError(error?.message || '充值交易发送失败')
    } finally {
      setSending(false)
    }
  }

  function handleWalletChange(next) {
    setWallet({ address: next.address || '', chainId: next.chainId ?? null })
    setWalletError('')
    setBindMessage('')
  }

  async function copyText(value) {
    if (!value || !navigator.clipboard) return
    try {
      await navigator.clipboard.writeText(value)
      setSendMessage('已复制')
    } catch {
      setSendError('复制失败，请手动选择文本复制')
    }
  }

  const configReady = configState.status === 'ready'
  const configData = configReady ? configState.data : null
  const receiveAddress = (configData && configData.receiveAddress) || ''
  const isPlatformWalletConnected =
    Boolean(wallet.address) && Boolean(receiveAddress) && isSameAddress(wallet.address, receiveAddress)

  const currentBound = isWalletBoundToAccount(boundWallets, {
    address: wallet.address,
    chainId: SEPOLIA_CHAIN_ID,
    platformAddress: receiveAddress,
  })
  const sendEnabled = Boolean(configReady && chainConfigUsable(configData))
  const configUnavailableMessage = configState.message || chainConfigUnavailableMessage(configData)
  const totalPages = Math.max(1, Math.ceil(deposits.total / deposits.limit))

  function changePage(nextPage) {
    if (nextPage < 1 || nextPage > totalPages || nextPage === deposits.page) return
    setDeposits((current) => ({ ...current, page: nextPage }))
  }

  return (
    <div className="page">
      <h1 className="page-title">ETH 充值</h1>
      <p className="page-sub">仅支持 Sepolia Testnet 原生 ETH；充值到账以链上扫描和后端入账状态为准。</p>

      <div className="deposit-grid">
        <section className="card deposit-panel">
          <div className="card-head">网络与钱包</div>
          <div className="deposit-panel-body">
            <div className="deposit-info-grid">
              <div><span className="deposit-label">当前网络</span><strong>{(configData && configData.networkName) || SEPOLIA_CHAIN_NAME}</strong></div>
              <div><span className="deposit-label">Chain ID</span><strong className="mono">{(configData && configData.chainId) || SEPOLIA_CHAIN_ID}</strong></div>
            </div>
            <WalletConnect onChange={handleWalletChange} />
            {wallet.address && !isSepoliaChain(wallet.chainId) ? <div className="order-msg error">当前网络错误，切换前不能绑定或充值。</div> : null}
            {walletLoading ? <div className="deposit-muted">正在读取已绑定钱包…</div> : null}
            {boundWallets.length > 0 ? (
              <div className="bound-wallets">
                <div className="deposit-label">当前账户已绑定地址</div>
                {(boundWallets.filter((item) => !(receiveAddress && isSameAddress(item.address, receiveAddress)))).map(
                  (item) => <div className="bound-wallet mono" key={item.id}>{item.address}</div>,
                )}
              </div>
            ) : null}
            {wallet.address && !currentBound ? (
              isPlatformWalletConnected ? (
                <div className="order-msg error">
                  当前连接的是平台资金钱包，平台钱包不能绑定到普通用户账户；请切换到自己的钱包后再绑定。
                </div>
              ) : (
                <button type="button" className="btn primary" onClick={handleBind} disabled={binding || !isSepoliaChain(wallet.chainId)}>
                  {binding ? '等待签名…' : '签名绑定当前钱包'}
                </button>
              )
            ) : null}
            {currentBound ? <div className="order-msg ok">当前钱包已绑定此 FELIX 账户</div> : null}
            {bindMessage ? <div className="order-msg ok">{bindMessage}</div> : null}
            {walletError ? <div className="order-msg error">{walletError}</div> : null}
          </div>
        </section>

        <section className="card deposit-panel">
          <div className="card-head">统一收款地址</div>
          <div className="deposit-panel-body">
            <div className="deposit-label">FELIX Sepolia ETH 收款地址</div>
            {!configReady ? <div className="deposit-muted">正在加载充值配置…</div> : null}
            {configReady && receiveAddress ? (
              <>
                <div className="receive-address mono">{receiveAddress}</div>
                <button type="button" className="btn btn-sm" onClick={() => copyText(receiveAddress)}>复制地址</button>
              </>
            ) : null}
            {configReady && !sendEnabled ? <div className="order-msg error">{configUnavailableMessage}</div> : null}
            {configReady && sendEnabled ? (
              <p className="deposit-muted">
                请只向此地址发送 Sepolia 原生 ETH，后台按 {configData.confirmations} 个区块确认后入账。不要发送主网 ETH、ERC-20 或其他资产。
              </p>
            ) : null}
          </div>
        </section>
      </div>

      <section className="card deposit-panel deposit-send-panel">
        <div className="card-head">发起充值</div>
        <div className="deposit-panel-body">
          <div className="field deposit-amount-field">
            <div className="field-label"><span>充值数量</span><span>最多 8 位小数</span></div>
            <div className="field-input"><input value={amount} onChange={(event) => setAmount(event.target.value)} inputMode="decimal" placeholder="0.00000000" aria-label="充值数量" /><span className="field-unit">ETH</span></div>
          </div>
          {amountError ? <div className="field-error">{amountError}</div> : null}
          <p className="deposit-muted">转账金额会以 BigInt 精确转换为 wei，不会四舍五入。交易提交后仍需等待 Indexer 确认，MetaMask 返回 hash 不代表已入账。</p>
          {!sendEnabled ? <div className="order-msg error">{configUnavailableMessage || '充值功能暂不可用。'}</div> : null}
          <button type="button" className="btn primary" onClick={handleSend} disabled={sending || !sendEnabled}>
            {sending ? '等待钱包确认…' : '发送 Sepolia ETH'}
          </button>
          {sendMessage ? <div className="order-msg ok">{sendMessage}</div> : null}
          {sendError ? <div className="order-msg error">{sendError}</div> : null}
          {submittedCredited ? (
            <div className="order-msg ok">交易已确认并入账：{shortHash(submittedCredited.tx_hash)}</div>
          ) : null}
        </div>
      </section>

      <section className="card deposit-panel">
        <div className="card-head">
          <span>充值历史</span>
          <button type="button" className="btn btn-sm" onClick={() => loadHistory({ background: true })} disabled={historyRefreshing}>{historyRefreshing ? '刷新中…' : '刷新'}</button>
        </div>
        {historyError ? <div className="asset-error deposit-history-error">{historyError}</div> : null}
        <div className="asset-table-wrap">
          <table className="grid deposit-table">
            <thead><tr><th>交易哈希</th><th>资产/数量</th><th>状态</th><th>区块</th><th>确认数</th><th>发送地址</th><th>收款地址</th><th>时间</th></tr></thead>
            <tbody>
              {historyLoading ? <tr><td colSpan={8} className="asset-empty">加载中…</td></tr> : null}
              {!historyLoading && deposits.items.length === 0 ? <tr><td colSpan={8} className="asset-empty">暂无充值记录</td></tr> : null}
              {!historyLoading ? deposits.items.map((item) => {
                const txUrl = etherscanTxUrl(item.tx_hash)
                return <tr key={item.id || item.tx_hash}>
                  <td className="mono" title={item.tx_hash}>{txUrl ? <a className="external-link" href={txUrl} target="_blank" rel="noreferrer">{shortHash(item.tx_hash)}</a> : shortHash(item.tx_hash)}</td>
                  <td>{item.asset || EMPTY_PLACEHOLDER}<br /><span className="mono">{item.amount || EMPTY_PLACEHOLDER}</span></td>
                  <td><span className={statusClass(item.status)}>{depositStatusLabel(item.status)}</span></td>
                  <td className="mono">{item.block_number ?? EMPTY_PLACEHOLDER}</td>
                  <td className="mono">{item.confirmations ?? 0}</td>
                  <td className="mono" title={item.from_address}>{shortAddress(item.from_address)}</td>
                  <td className="mono" title={item.to_address}>{shortAddress(item.to_address)}</td>
                  <td>{formatDateTime(item.created_at)}</td>
                </tr>
              }) : null}
            </tbody>
          </table>
        </div>
        <div className="deposit-pagination">
          <span>共 {deposits.total} 条 · 第 {deposits.page}/{totalPages} 页</span>
          <div><button type="button" className="btn btn-sm" onClick={() => changePage(deposits.page - 1)} disabled={deposits.page <= 1}>上一页</button><button type="button" className="btn btn-sm" onClick={() => changePage(deposits.page + 1)} disabled={deposits.page >= totalPages}>下一页</button></div>
        </div>
      </section>
    </div>
  )
}
