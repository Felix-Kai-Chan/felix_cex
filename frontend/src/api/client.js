// Market Data REST 请求层。
//
// 职责边界：本文件只负责「HTTP 传输、响应解析、错误归一化」，不包含任何业务逻辑。
// 业务方法（ticker / klines ...）统一放在 ./market.js。
//
// Base URL：
//   - 默认使用同源相对路径（空字符串），开发环境由 Vite dev proxy 转发到
//     http://localhost:8090（见 frontend/vite.config.js）。
//   - 生产环境可通过 VITE_MARKET_API_BASE_URL 显式指定行情服务地址。
//
// 之所以默认走相对路径而非直接写死 http://localhost:8090，是因为行情服务默认
// 不开启 CORS（CORSOrigins 为空），浏览器直连会被同源策略拦截；改为同源代理后
// 浏览器视为同源请求，无需依赖后端 CORS。

const RAW_BASE_URL = import.meta.env?.VITE_MARKET_API_BASE_URL ?? ''

// 去掉尾部斜杠，避免拼接出双斜杠。
export const MARKET_API_BASE_URL = RAW_BASE_URL.replace(/\/+$/, '')

// MarketApiError 统一封装三类失败：网络层、HTTP 非 2xx、JSON 解析失败。
// status 为 0 表示请求未到达服务端（网络错误/中断/解析失败）；业务组件可据此区分展示。
export class MarketApiError extends Error {
  /**
   * @param {string} message 面向用户/日志的可读错误信息
   * @param {object} [options]
   * @param {number} [options.status] HTTP 状态码；0 表示非 HTTP 层错误
   * @param {string} [options.code] 后端错误码或前端归一化类别
   * @param {string} [options.url] 请求的 URL，便于排查
   * @param {unknown} [options.cause] 原始错误
   */
  constructor(message, { status = 0, code = 'unknown_error', url = '', cause } = {}) {
    super(message)
    this.name = 'MarketApiError'
    this.status = status
    this.code = code
    this.url = url
    if (cause !== undefined) {
      this.cause = cause
    }
  }
}

// 拼接完整请求 URL，自动跳过空值参数（undefined / null / 空字符串）。
function buildUrl(path, params) {
  const normalizedPath = path.startsWith('/') ? path : `/${path}`
  const url = `${MARKET_API_BASE_URL}${normalizedPath}`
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

/**
 * 发起一次 GET 请求并解析 JSON。
 *
 * @param {string} path 以 / 开头的相对路径（例如 /api/v1/market/ticker）
 * @param {object} [options]
 * @param {Record<string, string | number | undefined | null>} [options.params] 查询参数
 * @param {AbortSignal} [options.signal] 中止信号，便于组件卸载时取消请求
 * @returns {Promise<any>} 解析后的 JSON 载荷
 * @throws {MarketApiError} 网络错误、HTTP 非 2xx 或 JSON 解析失败时抛出
 */
export async function requestJSON(path, { params, signal } = {}) {
  const url = buildUrl(path, params)

  let response
  try {
    response = await fetch(url, {
      method: 'GET',
      headers: { Accept: 'application/json' },
      signal,
    })
  } catch (err) {
    // 中止属于调用方主动取消，保持原始错误类型，交由调用方自行忽略。
    if (err && err.name === 'AbortError') {
      throw err
    }
    throw new MarketApiError('无法连接行情服务', {
      status: 0,
      code: 'network_error',
      url,
      cause: err,
    })
  }

  const text = await response.text()
  let payload
  if (text) {
    try {
      payload = JSON.parse(text)
    } catch (err) {
      throw new MarketApiError('行情服务返回了非法 JSON', {
        status: response.status,
        code: 'invalid_json',
        url,
        cause: err,
      })
    }
  }

  if (!response.ok) {
    // 后端统一错误结构：{ "error": { "code": "...", "message": "..." } }
    const code = payload?.error?.code ?? `http_${response.status}`
    const message = payload?.error?.message ?? `行情服务请求失败（HTTP ${response.status}）`
    throw new MarketApiError(message, { status: response.status, code, url })
  }

  return payload
}
