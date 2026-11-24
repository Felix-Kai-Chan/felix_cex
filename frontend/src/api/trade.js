// Trading API 请求层（FELIX 交易后端 :8080）。
//
// 与 Market Data API（./client.js，:8090）完全独立：
//   - 使用独立的 Base URL；
//   - 自动携带 Authorization: Bearer <token>；
//   - 401 时清理本地会话并广播 UNAUTHORIZED_EVENT，让 App 回到登录界面。
//
// Base URL 默认使用同源相对路径，开发环境由 Vite dev proxy 转发到 :8080
// （见 frontend/vite.config.js）；生产可用 VITE_TRADE_API_BASE_URL 覆盖。

import { clearSession, getToken, notifyUnauthorized, loadSession } from '../auth/session.js'
import { normalizeDecimal } from '../utils/format.js'

const RAW_BASE_URL = import.meta.env?.VITE_TRADE_API_BASE_URL ?? ''

export const TRADE_API_BASE_URL = RAW_BASE_URL.replace(/\/+$/, '')

// 交易对命名映射。
// 交易 API（本项目 Engine）使用 "BTC/USDT"，行情服务（Binance）使用 "BTCUSDT"。
// 前端各层一律显式通过下面两个常量/函数转换，禁止在业务代码里手写字符串拼接。
export const TRADE_SYMBOL = 'BTC/USDT'
export const MARKET_SYMBOL = 'BTCUSDT'

const MARKET_TO_TRADE_SYMBOL = { [MARKET_SYMBOL]: TRADE_SYMBOL }
const TRADE_TO_MARKET_SYMBOL = { [TRADE_SYMBOL]: MARKET_SYMBOL }

/**
 * 行情服务交易对 → 交易 API 交易对（例如 BTCUSDT → BTC/USDT）。
 * @param {string} marketSymbol
 * @returns {string} 未登记映射时原样返回
 */
export function toTradeSymbol(marketSymbol) {
  const key = String(marketSymbol || '').trim().toUpperCase()
  return MARKET_TO_TRADE_SYMBOL[key] || key
}

/**
 * 交易 API 交易对 → 行情服务交易对（例如 BTC/USDT → BTCUSDT）。
 * @param {string} tradeSymbol
 * @returns {string} 未登记映射时原样返回
 */
export function toMarketSymbol(tradeSymbol) {
  const key = String(tradeSymbol || '').trim().toUpperCase()
  return TRADE_TO_MARKET_SYMBOL[key] || key
}

// TradeApiError 统一封装网络层、HTTP 非 2xx 与 JSON 解析失败。
export class TradeApiError extends Error {
  constructor(message, { status = 0, code = 'unknown_error', url = '', cause } = {}) {
    super(message)
    this.name = 'TradeApiError'
    this.status = status
    this.code = code
    this.url = url
    if (cause !== undefined) {
      this.cause = cause
    }
  }
}

function buildUrl(path, params) {
  const normalizedPath = path.startsWith('/') ? path : `/${path}`
  const url = `${TRADE_API_BASE_URL}${normalizedPath}`
  if (!params) {
    return url
  }
  const search = new URLSearchParams()
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined || value === null || value === '') {
      continue
    }
    search.append(key, String(value))
  }
  const query = search.toString()
  return query ? `${url}?${query}` : url
}

// 后端错误结构有两种：{error:{code,message}}（行情服务）与 {error:"..."}（交易 API）。
function extractError(payload, status) {
  const err = payload?.error
  if (typeof err === 'string' && err) {
    return { code: `http_${status}`, message: err }
  }
  if (err && typeof err === 'object') {
    return {
      code: err.code ?? `http_${status}`,
      message: err.message ?? `交易服务请求失败（HTTP ${status}）`,
    }
  }
  return { code: `http_${status}`, message: `交易服务请求失败（HTTP ${status}）` }
}

export async function request(path, { method = 'GET', body, params, signal, auth = true, headers: extraHeaders } = {}) {
  const url = buildUrl(path, params)
  const headers = { Accept: 'application/json' }
  if (extraHeaders && typeof extraHeaders === 'object') {
    for (const [key, value] of Object.entries(extraHeaders)) {
      if (value !== undefined && value !== null) {
        headers[key] = value
      }
    }
  }
  if (body !== undefined) {
    headers['Content-Type'] = 'application/json'
  }
  if (auth) {
    const token = getToken()
    if (token) {
      headers.Authorization = `Bearer ${token}`
    }
  }

  let response
  try {
    response = await fetch(url, {
      method,
      headers,
      body: body === undefined ? undefined : JSON.stringify(body),
      signal,
    })
  } catch (err) {
    if (err && err.name === 'AbortError') {
      throw err
    }
    throw new TradeApiError('无法连接交易服务', {
      status: 0,
      code: 'network_error',
      url,
      cause: err,
    })
  }

  const text = await response.text()
  const contentType = String(response.headers?.get?.('content-type') || '').toLowerCase()

  // 先尝试解析，但绝不因为解析失败就立刻抛错：HTTP 状态与 Content-Type 才是
  // 判断响应性质的依据。Gin 未注册路由返回的 text/plain 404、代理返回的 HTML
  // 都属于「传输层/路由层问题」，必须与「业务 JSON 错误」区分开。
  let payload
  if (text) {
    try {
      payload = JSON.parse(text)
    } catch {
      payload = undefined
    }
  }

  if (response.status === 401) {
    if (!auth) {
      // 免认证请求（例如登录）返回 401 只代表「这次凭据不对」，
      // 不是已登录会话过期：不清理会话、不广播 UNAUTHORIZED_EVENT，
      // 并把后端返回的真实原因（如「用户名或密码错误」）交给调用方展示。
      if (payload && typeof payload === 'object') {
        const { code, message } = extractError(payload, 401)
        throw new TradeApiError(message, { status: 401, code: `login_${code}`, url })
      }
      throw new TradeApiError(describeNonJSONResponse(text, contentType, 401), {
        status: 401,
        code: 'invalid_json',
        url,
      })
    }
    // 已登录请求携带了令牌仍返回 401：说明令牌缺失/无效/过期，
    // 清理会话并通知 UI 回到登录界面。
    clearSession()
    notifyUnauthorized()
    throw new TradeApiError('登录已过期，请重新登录', {
      status: 401,
      code: 'unauthorized',
      url,
    })
  }

  if (!response.ok) {
    if (payload && typeof payload === 'object') {
      // 403（无权限）、5xx、业务错误等保留后端原始语义。
      const { code, message } = extractError(payload, response.status)
      throw new TradeApiError(message, { status: response.status, code, url })
    }
    // 非 JSON 错误体：保留真实 HTTP 状态码，给出可读原因，不再笼统报「非法 JSON」。
    throw new TradeApiError(describeNonJSONResponse(text, contentType, response.status), {
      status: response.status,
      code: 'invalid_json',
      url,
    })
  }

  // 2xx：空响应（204 等）返回 null；非 JSON 或 JSON 非法都视为协议错误。
  if (!text) {
    return null
  }
  if (payload === undefined) {
    throw new TradeApiError(describeNonJSONResponse(text, contentType, response.status), {
      status: response.status,
      code: 'invalid_json',
      url,
    })
  }

  return payload
}

// describeNonJSONResponse 把非 JSON 响应体压缩成一句可读说明。
// 只截取前若干字符，避免把大段内容（例如整页 HTML）带进 UI 或日志。
function describeNonJSONResponse(text, contentType, status) {
  const body = String(text || '').trim()
  if (!body) {
    return `交易服务返回了空响应（HTTP ${status}）`
  }
  if (contentType.includes('html') || body.startsWith('<')) {
    return `交易服务返回了 HTML 页面（HTTP ${status}）：接口可能不存在，或代理指向了前端页面`
  }
  // Gin 的默认 404/405 形如「404 page not found」。
  if (/^\d{3}\s+page not found$/i.test(body)) {
    return `交易服务返回了 HTTP ${status}：接口不存在（${body}）`
  }
  const snippet = body.length > 80 ? `${body.slice(0, 80)}…` : body
  return `交易服务返回了非 JSON 响应（HTTP ${status}）：${snippet}`
}

/**
 * 演示账户登录。
 * @param {{ username: string, password: string }} credentials
 * @returns {Promise<{ token: string, token_type: string, expires_at: string, user_id: string }>}
 */
export async function login({ username, password }) {
  return request('/api/v1/auth/login', {
    method: 'POST',
    auth: false,
    body: { username, password },
  })
}

function requireUserId() {
  const session = loadSession()
  if (!session) {
    throw new TradeApiError('未登录', { status: 401, code: 'unauthorized' })
  }
  return session.userId
}

/**
 * 查询当前登录用户某个资产的余额。
 * 后端要求路径携带 user_id，这里始终使用本地会话中的身份，避免越权。
 * @param {string} asset 例如 "BTC" / "USDT"
 * @param {{ signal?: AbortSignal }} [options]
 */
export async function getBalance(asset, { signal } = {}) {
  const userId = requireUserId()
  return request(`/api/v1/balance/${encodeURIComponent(userId)}/${encodeURIComponent(asset)}`, {
    signal,
  })
}

/**
 * 查询当前登录用户的资金流水。
 *
 * 响应：{ user_id, ledgers: [{ id, user_id, asset, amount, balance, frozen, type,
 *          order_id, trade_id, settlement_id, release_id, event_id, desc, created_at }] }
 * amount / balance / frozen 均为十进制字符串，created_at 为 RFC3339。
 *
 * @param {{ signal?: AbortSignal }} [options]
 */
export async function getLedger({ signal } = {}) {
  const userId = requireUserId()
  return request(`/api/v1/ledger/${encodeURIComponent(userId)}`, { signal })
}

/**
 * 批量查询多个资产余额。
 * @param {string[]} [assets]
 * @param {{ signal?: AbortSignal }} [options]
 * @returns {Promise<Record<string, {
 *   user_id: string, asset: string, available: string, frozen: string, total: string
 * } | undefined>>}
 */
export async function getBalances(assets = ['USDT', 'BTC'], { signal } = {}) {
  const responses = await Promise.all(assets.map((asset) => getBalance(asset, { signal })))
  const result = {}
  assets.forEach((asset, index) => {
    result[asset] = responses[index]
  })
  return result
}

/**
 * 校验并返回十进制字符串。
 *
 * 资金相关字段必须原样以字符串发给后端：后端解析器接受 JSON 字符串、
 * 明确拒绝 JSON Number（会把整数静默当成定点单位）。这里在发送前做一次
 * 防御性校验，避免把 Number 或科学计数法写进请求体。
 *
 * @param {unknown} value
 * @param {string} field
 * @returns {string}
 */
function requireDecimalString(value, field) {
  if (typeof value !== 'string') {
    throw new TradeApiError(`${field} 必须使用十进制字符串`, { status: 0, code: 'invalid_decimal' })
  }
  const normalized = normalizeDecimal(value)
  if (normalized == null) {
    throw new TradeApiError(`${field} 不是合法的十进制字符串`, { status: 0, code: 'invalid_decimal' })
  }
  return normalized
}

// 生成客户端幂等键。
// 后端 orders.client_order_id 列宽 64，UUID（36 字符）在范围内。
// 非安全上下文（非 localhost 的 http）下没有 crypto.randomUUID，降级为时间戳 + 随机串。
export function newClientOrderID() {
  const cryptoObj = globalThis.crypto
  if (cryptoObj && typeof cryptoObj.randomUUID === 'function') {
    try {
      return cryptoObj.randomUUID()
    } catch {
      /* 降级到下面的实现 */
    }
  }
  const random = Math.random().toString(36).slice(2, 10)
  return `c${Date.now().toString(36)}${random}`
}

/**
 * 提交订单。
 *
 * 请求体字段以后端 createOrderPayload 为准：
 *   { user_id?, symbol, side, order_type, time_in_force, expire_at?, price?, amount, client_order_id? }
 * 其中 price / amount 必须是十进制字符串；user_id 由令牌身份决定，这里不发送，
 * 避免前端成为越权入口。
 *
 * 响应：{ order_id, order_type, time_in_force, status, message, trades?: [{ price, quantity }] }
 *
 * @param {{
 *   symbol?: string, side: 'BUY' | 'SELL', orderType?: string, timeInForce?: string,
 *   price?: string, amount: string, clientOrderId?: string, expireAt?: number
 * }} params
 * @param {{ signal?: AbortSignal }} [options]
 */
export async function createOrder(
  {
    symbol = TRADE_SYMBOL,
    side,
    orderType = 'LIMIT',
    timeInForce = 'GTC',
    price,
    amount,
    clientOrderId,
    expireAt,
  } = {},
  { signal } = {}
) {
  const body = {
    symbol,
    side: String(side || '').toUpperCase(),
    order_type: String(orderType || '').toUpperCase(),
    time_in_force: String(timeInForce || '').toUpperCase(),
    amount: requireDecimalString(amount, 'amount'),
  }

  // 市价单不携带价格；限价单必须携带。
  if (price !== undefined && price !== null && price !== '') {
    body.price = requireDecimalString(price, 'price')
  }
  if (typeof expireAt === 'number' && expireAt > 0) {
    body.expire_at = expireAt
  }
  body.client_order_id = clientOrderId || newClientOrderID()

  return request('/api/v1/orders', { method: 'POST', body, signal })
}

/**
 * 查询单个订单（只能是当前登录用户自己的订单）。
 *
 * 响应：{ order_id, user_id, symbol, side, order_type, time_in_force,
 *        price, amount, remaining, status, created_at }
 *
 * @param {string} orderId
 * @param {{ signal?: AbortSignal }} [options]
 */
export async function getOrder(orderId, { signal } = {}) {
  if (!orderId) {
    throw new TradeApiError('缺少订单号', { status: 0, code: 'invalid_argument' })
  }
  return request(`/api/v1/orders/${encodeURIComponent(orderId)}`, { signal })
}

/**
 * 查询当前登录用户订单列表。
 *
 * 后端 GET /api/v1/orders 支持：
 *   status：逗号分隔的 NEW / PARTIALLY_FILLED / FILLED / CANCELED / EXPIRED
 *   limit ：默认 100，上限 500
 * user_id 由令牌身份决定，这里不发送。
 *
 * 响应：{ user_id, orders: [{ order_id, user_id, symbol, side, order_type,
 *        time_in_force, price, amount, remaining, status, created_at }] }
 *
 * @param {{ status?: string, limit?: number }} [params]
 * @param {{ signal?: AbortSignal }} [options]
 */
export async function listOrders({ status, limit } = {}, { signal } = {}) {
  return request('/api/v1/orders', { params: { status, limit }, signal })
}

/**
 * 查询当前登录用户成交明细（按时间倒序）。
 *
 * 响应：{ user_id, trades: [{ trade_id, order_id, symbol, side, price, quantity, timestamp }] }
 * timestamp 为 Unix 毫秒整数，与订单 created_at（RFC3339）不同，展示时需分别解析。
 *
 * @param {{ limit?: number }} [params]
 * @param {{ signal?: AbortSignal }} [options]
 */
export async function listTrades({ limit } = {}, { signal } = {}) {
  return request('/api/v1/trades', { params: { limit }, signal })
}

/**
 * 撤销订单。订单归属由令牌身份决定，无需也不应传 user_id。
 *
 * 成功响应：{ message: '订单已撤销' }；失败为 400 + { error: '具体原因' }。
 *
 * @param {string} orderId
 * @param {{ signal?: AbortSignal }} [options]
 */
export async function cancelOrder(orderId, { signal } = {}) {
  if (!orderId) {
    throw new TradeApiError('缺少订单号', { status: 0, code: 'invalid_argument' })
  }
  return request(`/api/v1/orders/${encodeURIComponent(orderId)}`, {
    method: 'DELETE',
    signal,
  })
}
