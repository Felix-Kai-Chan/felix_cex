import { request } from './trade.js'

export async function register({ username, password }) {
  return request('/api/v1/auth/register', {
    method: 'POST',
    auth: false,
    body: { username, password },
  })
}

export function validateRegistration({ username, password, confirmPassword }) {
  const name = String(username || '').trim()
  if (!/^[a-zA-Z0-9_]{3,32}$/.test(name)) {
    return '用户名必须为 3-32 位字母、数字或下划线'
  }
  if (typeof password !== 'string') {
    return '密码必须是文本'
  }
  const passwordBytes = new TextEncoder().encode(password).length
  if (passwordBytes < 10 || passwordBytes > 72) {
    return '密码长度必须在 10 到 72 字节之间'
  }
  if (password !== confirmPassword) {
    return '两次输入的密码不一致'
  }
  return ''
}

export function registrationErrorMessage(error) {
  // 后端注册冲突返回 HTTP 409；兼容 TradeApiError 与普通错误对象。
  if (error?.status === 409) {
    return '用户名已被占用'
  }
  return error?.message || '注册失败，请稍后再试'
}
