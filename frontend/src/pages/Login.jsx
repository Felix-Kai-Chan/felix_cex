import { useState } from 'react'
import { login } from '../api/trade.js'
import { saveSession } from '../auth/session.js'
import Register from './Register.jsx'

// 最小演示登录界面：仅提交演示账户凭据，成功后保存令牌并进入交易页。
export default function Login({ onLoggedIn }) {
  const [mode, setMode] = useState('login')
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState('')

  if (mode === 'register') {
    return <Register onRegistered={onLoggedIn} onSwitchToLogin={() => setMode('login')} />
  }

  async function handleSubmit(event) {
    event.preventDefault()
    if (submitting) {
      return
    }
    setSubmitting(true)
    setError('')
    try {
      const result = await login({ username: username.trim(), password })
      const session = {
        token: result.token,
        userId: result.user_id,
        expiresAt: result.expires_at || null,
      }
      saveSession(session)
      onLoggedIn(session)
    } catch (err) {
      setError(err && err.message ? err.message : '登录失败，请稍后再试')
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <div className="login-shell">
      <form className="card login-card" onSubmit={handleSubmit}>
        <div className="card-head">登录 FELIX</div>
        <p className="login-hint">使用后端配置的演示账户登录，用于访问真实账户余额与资金流水。</p>

        <div className="field">
          <div className="field-label">
            <span>账户</span>
          </div>
          <div className="field-input">
            <input
              value={username}
              onChange={(e) => setUsername(e.target.value)}
              autoComplete="username"
              aria-label="账户"
              placeholder="演示账户"
            />
          </div>
        </div>

        <div className="field">
          <div className="field-label">
            <span>密码</span>
          </div>
          <div className="field-input">
            <input
              type="password"
              value={password}
              onChange={(e) => setPassword(e.target.value)}
              autoComplete="current-password"
              aria-label="密码"
              placeholder="密码"
            />
          </div>
        </div>

        {error ? <div className="login-error">{error}</div> : null}

        <button type="submit" className="btn primary login-submit" disabled={submitting}>
          {submitting ? '登录中…' : '登录'}
        </button>
        <button type="button" className="login-switch" onClick={() => setMode('register')} disabled={submitting}>
          创建新账户
        </button>
      </form>
    </div>
  )
}
