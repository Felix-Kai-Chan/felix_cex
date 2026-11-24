import { useCallback, useEffect, useMemo, useState } from 'react'
import TopBar from './components/TopBar.jsx'
import BrandFooter from './components/BrandFooter.jsx'
import Exchange from './pages/Exchange.jsx'
import BotCenter from './pages/BotCenter.jsx'
import Assets from './pages/Assets.jsx'
import Deposit from './pages/Deposit.jsx'
import Withdraw from './pages/Withdraw.jsx'
import Login from './pages/Login.jsx'
import { clearSession, loadSession, UNAUTHORIZED_EVENT } from './auth/session.js'

// 导航项只描述 key 与文案；具体页面节点在组件内向页面注入导航回调，
// 这样「资产页 → ETH 充值页」这类跳转不需要全局状态。
const NAV_ITEMS = [
  { key: 'exchange', label: '交易' },
  { key: 'bots', label: 'Bot Center' },
  { key: 'assets', label: '资产' },
  { key: 'deposit', label: 'ETH 充值' },
  { key: 'withdraw', label: 'ETH 提款' },
]

export default function App() {
  const [page, setPage] = useState('exchange')
  const [session, setSession] = useState(() => loadSession())

  useEffect(() => {
    document.title = 'FELIX CEX | Digital Asset Exchange'
  }, [])

  // 令牌失效（401）时由 API 客户端广播，回到登录界面。
  useEffect(() => {
    function handleUnauthorized() {
      setSession(null)
    }
    window.addEventListener(UNAUTHORIZED_EVENT, handleUnauthorized)
    return () => window.removeEventListener(UNAUTHORIZED_EVENT, handleUnauthorized)
  }, [])

  const handleLoggedIn = useCallback((next) => {
    setSession(next)
    setPage('exchange')
  }, [])

  const handleLogout = useCallback(() => {
    clearSession()
    setSession(null)
  }, [])

  // Deposit 的 active 由 page 派生，必须参与 memo 依赖，否则会被冻结在首次渲染的值上
  // （首屏是 exchange，Deposit 将永远收不到 active=true）。
  // 这里只依赖派生出的布尔值：在交易/Bot/资产之间切换时依赖不变，页面节点保持同一引用，
  // 不会产生多余重建；只有进出充值页才需要更新 —— 而 wrapper 的 key 稳定，
  // 因此组件实例不会被卸载重建，各页面内部状态仍会保留。
  const depositActive = page === 'deposit'

  const pages = useMemo(
    () => [
      { key: 'exchange', label: '交易', node: <Exchange /> },
      { key: 'bots', label: 'Bot Center', node: <BotCenter /> },
      { key: 'assets', label: '资产', node: <Assets onNavigate={setPage} /> },
      { key: 'deposit', label: 'ETH 充值', node: <Deposit active={depositActive} /> },
      { key: 'withdraw', label: 'ETH 提款', node: <Withdraw active={page === 'withdraw'} /> },
    ],
    [depositActive, setPage]
  )

  if (!session) {
    return <Login onLoggedIn={handleLoggedIn} />
  }

  return (
    <div className="app">
      <TopBar page={page} onNavigate={setPage} pages={NAV_ITEMS} user={session.userId} onLogout={handleLogout} />
      <main className="app-main">
        {pages.map((p) => (
          <div key={p.key} hidden={p.key !== page}>
            {p.node}
          </div>
        ))}
      </main>
      <BrandFooter />
    </div>
  )
}
