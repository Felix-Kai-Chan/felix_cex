// Market Data Service 行情 REST API 方法。
//
// 所有接口路径与返回结构均以 internal/marketapi/server.go 的实际路由与
// internal/marketdata/types.go 的 JSON 契约为准。
//
// 精度约定：价格、数量、成交额等字段一律保持后端返回的 decimal string，
// 本层不做任何 Number 转换，避免精度损失。数值转换仅发生在图表渲染处
// （见 src/utils/format.js 的 toChartNumber）。
//
// 每个方法都接受 { signal } 选项，方便组件卸载时通过 AbortController 取消请求。

import { requestJSON } from './client.js'

const MARKET_ROOT = '/api/v1/market'

/**
 * GET /api/v1/market/ticker?symbol=BTCUSDT
 * @param {string} symbol 交易对，例如 'BTCUSDT'
 * @param {{ signal?: AbortSignal }} [options]
 * @returns {Promise<import('../types/market.js').Ticker>}
 */
export function getTicker(symbol, { signal } = {}) {
  return requestJSON(`${MARKET_ROOT}/ticker`, { params: { symbol }, signal })
}

/**
 * GET /api/v1/market/tickers
 * @param {{ signal?: AbortSignal }} [options]
 * @returns {Promise<import('../types/market.js').Ticker[]>}
 */
export function getTickers({ signal } = {}) {
  return requestJSON(`${MARKET_ROOT}/tickers`, { signal })
}

/**
 * GET /api/v1/market/bookTicker?symbol=BTCUSDT
 * 注意：仅返回最优买价/卖价，并非完整盘口深度。
 * @param {string} symbol 交易对，例如 'BTCUSDT'
 * @param {{ signal?: AbortSignal }} [options]
 * @returns {Promise<import('../types/market.js').BookTicker>}
 */
export function getBookTicker(symbol, { signal } = {}) {
  return requestJSON(`${MARKET_ROOT}/bookTicker`, { params: { symbol }, signal })
}

/**
 * GET /api/v1/market/klines?symbol=BTCUSDT&interval=1m&limit=500
 * @param {string} symbol 交易对，例如 'BTCUSDT'
 * @param {string} interval K 线周期，例如 '1m' | '5m' | '15m' | '1h' | '4h' | '1d'
 * @param {number} [limit] 返回数量，后端范围 1..500，省略时后端默认 100
 * @param {{ signal?: AbortSignal }} [options]
 * @returns {Promise<import('../types/market.js').Kline[]>} 按 open_time 升序
 */
export function getKlines(symbol, interval, limit, { signal } = {}) {
  return requestJSON(`${MARKET_ROOT}/klines`, {
    params: { symbol, interval, limit },
    signal,
  })
}

/**
 * GET /api/v1/market/depth?symbol=BTCUSDT&limit=12
 * 返回 Binance 外部市场部分深度快照（bids 降序、asks 升序）。
 * limit 上限由后端缓存档位数量约束（当前为 20）。
 * @param {string} symbol 交易对，例如 'BTCUSDT'
 * @param {number} [limit] 返回档位数量，省略时后端默认 12
 * @param {{ signal?: AbortSignal }} [options]
 * @returns {Promise<import('../types/market.js').Depth>}
 */
export function getDepth(symbol, limit, { signal } = {}) {
  return requestJSON(`${MARKET_ROOT}/depth`, {
    params: { symbol, limit },
    signal,
  })
}

/**
 * GET /api/v1/market/aggTrades?symbol=BTCUSDT&limit=30
 * 返回 Binance 外部市场最近聚合成交，最新在前。
 * limit 上限由后端缓存容量约束（当前为 500）。
 * @param {string} symbol 交易对，例如 'BTCUSDT'
 * @param {number} [limit] 返回条数，省略时后端默认 30
 * @param {{ signal?: AbortSignal }} [options]
 * @returns {Promise<import('../types/market.js').AggTrade[]>}
 */
export function getAggTrades(symbol, limit, { signal } = {}) {
  return requestJSON(`${MARKET_ROOT}/aggTrades`, {
    params: { symbol, limit },
    signal,
  })
}

/**
 * GET /api/v1/market/status?symbol=BTCUSDT
 * @param {string} symbol 交易对，例如 'BTCUSDT'
 * @param {{ signal?: AbortSignal }} [options]
 * @returns {Promise<import('../types/market.js').MarketStatus>}
 */
export function getMarketStatus(symbol, { signal } = {}) {
  return requestJSON(`${MARKET_ROOT}/status`, { params: { symbol }, signal })
}

/**
 * GET /api/v1/market/statuses
 * @param {{ signal?: AbortSignal }} [options]
 * @returns {Promise<import('../types/market.js').MarketStatus[]>}
 */
export function getMarketStatuses({ signal } = {}) {
  return requestJSON(`${MARKET_ROOT}/statuses`, { signal })
}

/**
 * GET /api/v1/market/symbols
 * @param {{ signal?: AbortSignal }} [options]
 * @returns {Promise<import('../types/market.js').SymbolsResponse>}
 */
export function getSymbols({ signal } = {}) {
  return requestJSON(`${MARKET_ROOT}/symbols`, { signal })
}

/**
 * GET /health
 * @param {{ signal?: AbortSignal }} [options]
 * @returns {Promise<import('../types/market.js').HealthResponse>}
 */
export function getMarketHealth({ signal } = {}) {
  return requestJSON('/health', { signal })
}

/**
 * GET /ready
 * @param {{ signal?: AbortSignal }} [options]
 * @returns {Promise<import('../types/market.js').ReadyResponse>} 就绪返回状态与交易对；未就绪抛 MarketApiError(503, not_ready)
 */
export function getMarketReady({ signal } = {}) {
  return requestJSON('/ready', { signal })
}
