// 登录会话存储（localStorage）。
//
// 只保存令牌与身份的最小信息，不保存密码。刷新页面时由此恢复登录态；
// 令牌过期或后端返回 401 时调用 clearSession() 退出登录。
//
// 存储失败必须让调用方感知：saveSession() 在写入或回读校验失败时抛出
// SessionStorageError，避免出现「界面显示登录成功、实际没有存下令牌」的假成功。

const TOKEN_KEY = 'felix.auth.token'
const USER_KEY = 'felix.auth.user_id'
const EXPIRES_KEY = 'felix.auth.expires_at'

// UNAUTHORIZED_EVENT 用于跨组件广播「已失效」，App 监听后回到登录界面。
export const UNAUTHORIZED_EVENT = 'felix:unauthorized'

// 面向用户的统一提示：不包含令牌、密码等任何敏感值。
const STORAGE_FAILED_MESSAGE = '浏览器无法保存登录状态，请检查浏览器存储设置后重试'

/**
 * 会话存储错误。
 * code 取值：
 *   invalid_session            —— 传入的会话缺少 token / userId
 *   storage_unavailable        —— 当前环境没有可用的 localStorage
 *   storage_write_failed       —— 写入 localStorage 失败（隐私模式、配额、被拦截等）
 *   storage_verification_failed —— 写入后回读不一致
 */
export class SessionStorageError extends Error {
  constructor(message, { code = 'storage_write_failed', cause } = {}) {
    super(message)
    this.name = 'SessionStorageError'
    this.code = code
    if (cause !== undefined) {
      this.cause = cause
    }
  }
}

function storage() {
  try {
    const target = globalThis.window?.localStorage
    return target ?? null
  } catch {
    // 某些浏览器在访问 localStorage 属性本身时就会抛异常
    return null
  }
}

function safeGet(key) {
  const store = storage()
  if (!store) {
    return null
  }
  try {
    return store.getItem(key)
  } catch {
    return null
  }
}

/**
 * 写入一个键，并把结果反馈给调用方。
 * @returns {boolean} true 表示已写入
 */
function safeSet(key, value) {
  const store = storage()
  if (!store) {
    return false
  }
  try {
    store.setItem(key, value)
    return true
  } catch {
    return false
  }
}

function safeRemove(key) {
  const store = storage()
  if (!store) {
    return
  }
  try {
    store.removeItem(key)
  } catch {
    /* 清理失败不影响主流程，下次 loadSession 仍会按内容判定为无效会话 */
  }
}

/**
 * 读取当前会话。令牌缺失或已过期时返回 null 并顺带清理。
 * @returns {{ token: string, userId: string, expiresAt: string | null } | null}
 */
export function loadSession() {
  const token = safeGet(TOKEN_KEY)
  const userId = safeGet(USER_KEY)
  if (!token || !userId) {
    // 不完整的会话（只写入了一半）不做保留，避免脏状态。
    if (token || userId) {
      clearSession()
    }
    return null
  }

  const expiresAt = safeGet(EXPIRES_KEY)
  if (expiresAt) {
    const expiresMs = Date.parse(expiresAt)
    if (Number.isFinite(expiresMs) && expiresMs <= Date.now()) {
      clearSession()
      return null
    }
  }

  return { token, userId, expiresAt: expiresAt || null }
}

/**
 * 保存登录结果。
 *
 * 任一关键字段写入失败都会清理本次不完整的会话并抛出 SessionStorageError，
 * 调用方（登录页）必须捕获并展示错误，不能当作登录成功。
 *
 * @param {{ token: string, userId: string, expiresAt?: string | null }} session
 * @throws {SessionStorageError}
 */
export function saveSession({ token, userId, expiresAt } = {}) {
  if (!token || !userId) {
    throw new SessionStorageError('登录结果缺少令牌或用户标识，未保存登录状态', {
      code: 'invalid_session',
    })
  }

  if (!storage()) {
    throw new SessionStorageError(STORAGE_FAILED_MESSAGE, { code: 'storage_unavailable' })
  }

  const wroteToken = safeSet(TOKEN_KEY, token)
  const wroteUser = safeSet(USER_KEY, userId)
  let wroteExpires = true
  if (expiresAt) {
    wroteExpires = safeSet(EXPIRES_KEY, expiresAt)
  } else {
    safeRemove(EXPIRES_KEY)
  }

  if (!wroteToken || !wroteUser || !wroteExpires) {
    // 写入部分成功时立即清掉，避免留下无法使用的半截会话。
    clearSession()
    throw new SessionStorageError(STORAGE_FAILED_MESSAGE, { code: 'storage_write_failed' })
  }

  // 回读校验：确认关键字段真的落盘，而不是仅 setItem 没报错。
  const verifiedToken = safeGet(TOKEN_KEY)
  const verifiedUser = safeGet(USER_KEY)
  if (verifiedToken !== token || verifiedUser !== userId) {
    clearSession()
    throw new SessionStorageError(STORAGE_FAILED_MESSAGE, { code: 'storage_verification_failed' })
  }
}

// 清理登录态（退出登录、令牌失效、会话不完整时调用）。
export function clearSession() {
  safeRemove(TOKEN_KEY)
  safeRemove(USER_KEY)
  safeRemove(EXPIRES_KEY)
}

// 读取当前有效令牌（供 API 客户端使用）。
export function getToken() {
  const session = loadSession()
  return session ? session.token : null
}

// 广播登录失效，让 UI 回到登录界面。
export function notifyUnauthorized() {
  try {
    globalThis.window?.dispatchEvent(new Event(UNAUTHORIZED_EVENT))
  } catch {
    /* 忽略非浏览器环境 */
  }
}
