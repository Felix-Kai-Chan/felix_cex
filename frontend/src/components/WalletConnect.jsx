import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import {
  connectWallet,
  getInjectedProvider,
  isSepoliaChain,
  normalizeChainId,
  readAccounts,
  readChainId,
  SEPOLIA_CHAIN_ID,
  SEPOLIA_CHAIN_NAME,
  subscribeProvider,
  switchToSepolia,
} from '../utils/ethereum.js'

function shortenAddress(address) {
  if (!address) return '未连接'
  return `${address.slice(0, 6)}…${address.slice(-4)}`
}

// 钱包连接与网络状态组件。
//
// 事件监听在挂载时注册、卸载时清理；回调通过 ref 传递，避免父组件每次渲染
// 都产生新的函数引用导致 useEffect 反复重跑（会不断触发刷新形成死循环）。
export default function WalletConnect({ onChange }) {
  const provider = useMemo(() => getInjectedProvider(), [])
  const [address, setAddress] = useState('')
  const [chainId, setChainId] = useState(null)
  const [loading, setLoading] = useState(false)
  const [networkLoading, setNetworkLoading] = useState(false)
  const [error, setError] = useState('')

  const onChangeRef = useRef(onChange)
  const stateRef = useRef({ address: '', chainId: null })

  useEffect(() => {
    onChangeRef.current = onChange
  }, [onChange])

  const publish = useCallback((nextAddress, nextChainId) => {
    const next = { address: nextAddress || '', chainId: nextChainId ?? null }
    stateRef.current = next
    setAddress(next.address)
    setChainId(next.chainId)
    onChangeRef.current?.(next)
  }, [])

  const refresh = useCallback(async () => {
    if (!provider) return
    const [accounts, rawChainId] = await Promise.all([readAccounts(provider), readChainId(provider)])
    publish(accounts[0] || '', normalizeChainId(rawChainId))
  }, [provider, publish])

  useEffect(() => {
    if (!provider) return undefined
    let cancelled = false
    refresh().catch(() => {
      if (!cancelled) setError('无法读取 MetaMask 当前状态')
    })
    const unsubscribeAccounts = subscribeProvider(provider, 'accountsChanged', (accounts) => {
      const next = Array.isArray(accounts) ? accounts[0] || '' : ''
      publish(next, stateRef.current.chainId)
      setError('')
    })
    const unsubscribeChain = subscribeProvider(provider, 'chainChanged', (rawChainId) => {
      publish(stateRef.current.address, normalizeChainId(rawChainId))
      setError('')
    })
    return () => {
      cancelled = true
      unsubscribeAccounts()
      unsubscribeChain()
    }
  }, [provider, refresh, publish])

  async function handleConnect() {
    if (!provider) {
      setError('未检测到 MetaMask，请先安装浏览器钱包插件')
      return
    }
    setLoading(true)
    setError('')
    try {
      const result = await connectWallet(provider)
      publish(result.address, result.chainId)
    } catch (err) {
      setError(err?.message || '连接 MetaMask 失败')
    } finally {
      setLoading(false)
    }
  }

  async function handleSwitch() {
    if (!provider) {
      setError('未检测到 MetaMask，请先安装浏览器钱包插件')
      return
    }
    setNetworkLoading(true)
    setError('')
    try {
      await switchToSepolia(provider)
      publish(address, SEPOLIA_CHAIN_ID)
    } catch (err) {
      setError(err?.message || '切换网络失败')
    } finally {
      setNetworkLoading(false)
    }
  }

  const connected = Boolean(address)
  const onSepolia = isSepoliaChain(chainId)

  return (
    <div className="wallet-connect">
      <div className="wallet-connect-row">
        <div>
          <div className="deposit-label">MetaMask 钱包</div>
          <div className="wallet-value mono">{shortenAddress(address)}</div>
        </div>
        {connected ? (
          <span className={`wallet-status ${onSepolia ? 'ok' : 'warn'}`}>{onSepolia ? SEPOLIA_CHAIN_NAME : '网络不匹配'}</span>
        ) : (
          <button type="button" className="btn btn-sm primary" onClick={handleConnect} disabled={loading}>
            {loading ? '连接中…' : '连接钱包'}
          </button>
        )}
      </div>
      {connected ? <div className="wallet-address mono">{address}</div> : null}
      {connected && !onSepolia ? (
        <button type="button" className="btn btn-sm" onClick={handleSwitch} disabled={networkLoading}>
          {networkLoading ? '切换中…' : `切换到 ${SEPOLIA_CHAIN_NAME}`}
        </button>
      ) : null}
      {error ? <div className="order-msg error">{error}</div> : null}
    </div>
  )
}
