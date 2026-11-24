import { useState } from 'react'
import { register, registrationErrorMessage, validateRegistration } from '../api/auth.js'
import { login } from '../api/trade.js'
import { saveSession } from '../auth/session.js'

// 注册页：注册成功后直接用同一份凭据登录并进入交易页。
// 后端 POST /auth/register 只返回 user_id / username，不签发 Token，
// 因此这里必须再调用一次登录接口，绝不臆造会话。
export default function Register({ onRegistered, onSwitchToLogin }) {
  const [username, setUsername] = useState('')
  const [password, setPassword] = useState('')
  const [confirmPassword, setConfirmPassword] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const [error, setError] = useState('')
  const [fieldError, setFieldError] = useState('')

  function handleSubmit(event) {
    event.preventDefault()
    if (submitting) {
      return
    }
    const invalid = validateRegistration({ username, password, confirmPassword })
    if (invalid) {
      setFieldError(invalid)
      setError('')
      return
    }
    setFieldError('')
    setSubmitting(true)
    setError('')
    const trimmed = username.trim()
    register({ username: trimmed, password })
      .then(() => login({ username: trimmed, password }))
      .then((result) => {
        const session = {
          token: result.token,
          userId: result.user_id,
          expiresAt: result.expires_at || null,
        }
        saveSession(session)
        onRegistered(session)
      })
      .catch((err) => {
        setError(registrationErrorMessage(err))
      })
      .finally(() => {
        setSubmitting(false)
      })
  }

  return (
    <div className="login-shell">
      <form className="card login-card" onSubmit={handleSubmit}>
        <div className="card-head">注册 FELIX 账户</div>
        <p className="login-hint">
          用户名 3-32 位字母、数字或下划线；密码 10-72 字节。注册成功后自动登录。
        </p>

        <div className="field">
          <div className="field-label">
            <span>用户名</span>
          </div>
          <div className="field-input">
            <input
              value={username}
              onChange={(e) => setUsername(e.target.value)}
              autoComplete="username"
              aria-label="用户名"
              placeholder="3-32 位字母数字下划线"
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
              autoComplete="new-password"
              aria-label="密码"
              placeholder="至少 10 个字符"
            />
          </div>
        </div>

        <div className="field">
          <div className="field-label">
            <span>确认密码</span>
          </div>
          <div className="field-input">
            <input
              type="password"
              value={confirmPassword}
              onChange={(e) => setConfirmPassword(e.target.value)}
              autoComplete="new-password"
              aria-label="确认密码"
              placeholder="再次输入密码"
            />
          </div>
        </div>

        {fieldError ? <div className="field-error">{fieldError}</div> : null}
        {error ? <div className="login-error">{error}</div> : null}

        <button type="submit" className="btn primary login-submit" disabled={submitting}>
          {submitting ? '注册中…' : '注册'}
        </button>

        <button type="button" className="login-switch" onClick={onSwitchToLogin} disabled={submitting}>
          已有账户？返回登录
        </button>
      </form>
    </div>
  )
}
