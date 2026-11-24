// Bot Center API 请求层。
//
// 所有 Bot 状态与控制都来自后端真实运行时（GET /api/v1/bots 等），
// 前端不在浏览器内维护任何 Bot 状态；刷新页面后重新拉取即可恢复真实状态。

import { request } from './trade.js'

/**
 * 查询全部 Bot 的真实运行状态。
 * 响应：{ halted: boolean, bots: Snapshot[] }
 * @param {{ signal?: AbortSignal }} [options]
 */
export async function listBots({ signal } = {}) {
  return request('/api/v1/bots', { signal })
}

/**
 * 查询单个 Bot 状态。
 * @param {string} id
 * @param {{ signal?: AbortSignal }} [options]
 */
export async function getBot(id, { signal } = {}) {
  return request(`/api/v1/bots/${encodeURIComponent(id)}`, { signal })
}

async function control(id, action, { signal } = {}) {
  return request(`/api/v1/bots/${encodeURIComponent(id)}/${action}`, {
    method: 'POST',
    signal,
  })
}

export function startBot(id, options) {
  return control(id, 'start', options)
}

export function pauseBot(id, options) {
  return control(id, 'pause', options)
}

export function resumeBot(id, options) {
  return control(id, 'resume', options)
}

export function stopBot(id, options) {
  return control(id, 'stop', options)
}

/**
 * 给指定 Bot 账户充值（后端管理端接口 POST /api/v1/admin/bots/{bot_id}/fund）。
 *
 * 约定：
 *   - botId 必须是运行时 Bot ID（maker / taker-a / taker-b），不能传 bot_maker 这类账户名；
 *   - 目标账户由后端白名单决定，请求体不携带 user_id，前端也无法指定；
 *   - amount 必须是十进制字符串，request_id 用于后端幂等（重复请求不会重复入账）。
 *
 * 响应：{ status: 'funded', bot_id, user_id, asset, amount, request_id, event_id, balance? }
 * 错误：400 参数非法 / 401 未登录 / 403 非管理员 / 404 不在白名单 /
 *       409 request_id 重复 / 500 资金事务失败 / 503 充值能力未启用
 *
 * @param {string} botId
 * @param {{ asset: string, amount: string, requestID: string, description?: string }} params
 * @param {{ signal?: AbortSignal }} [options]
 */
export async function fundBot(botId, { asset, amount, requestID, description = '' } = {}, { signal } = {}) {
  return request(`/api/v1/admin/bots/${encodeURIComponent(botId)}/fund`, {
    method: 'POST',
    signal,
    body: {
      asset,
      amount,
      request_id: requestID,
      description,
    },
  })
}

/**
 * 查询指定 Bot 当前生效的交易参数（管理端接口）。
 *
 * 响应：{ bot_id, role, limits: {...}, defaults: {...}, updated_at, updated_by? }
 * 错误：401 未登录 / 403 非管理员 / 404 Bot 不在允许列表 / 503 Bot 运行时未启用
 *
 * @param {string} id 运行时 Bot ID（maker / taker-a / taker-b）
 * @param {{ signal?: AbortSignal }} [options]
 */
export async function getBotLimits(id, { signal } = {}) {
  return request(`/api/v1/admin/bots/${encodeURIComponent(id)}/limits`, { signal })
}

/**
 * 更新指定 Bot 的交易参数（管理端接口，PUT 部分更新）。
 *
 * payload 只包含需要修改的字段；数量/金额必须是十进制字符串，
 * 整数字段（间隔、订单数、bps）为 Number。后端校验失败返回 400 且不生效。
 *
 * @param {string} id
 * @param {Record<string, string|number>} payload
 * @param {{ signal?: AbortSignal }} [options]
 */
export async function updateBotLimits(id, payload, { signal } = {}) {
  return request(`/api/v1/admin/bots/${encodeURIComponent(id)}/limits`, {
    method: 'PUT',
    body: payload,
    signal,
  })
}

/**
 * 把指定 Bot 的参数恢复为内置默认值（管理端接口）。
 * @param {string} id
 * @param {{ signal?: AbortSignal }} [options]
 */
export async function resetBotLimits(id, { signal } = {}) {
  return request(`/api/v1/admin/bots/${encodeURIComponent(id)}/limits/reset`, {
    method: 'POST',
    signal,
  })
}

/**
 * 全局紧急停止：停止全部 Bot 并进入 halted 状态。
 * @param {{ signal?: AbortSignal }} [options]
 */
export async function stopAllBots({ signal } = {}) {
  return request('/api/v1/bot-control/stop-all', { method: 'POST', signal })
}

/**
 * 解除全局紧急停止（不会自动启动任何 Bot）。
 * @param {{ signal?: AbortSignal }} [options]
 */
export async function clearHalt({ signal } = {}) {
  return request('/api/v1/bot-control/clear-halt', { method: 'POST', signal })
}

export const ROLE_LABEL = {
  maker: '做市 · 双边被动挂单',
  taker_buy: '主动买方 · 跨越卖盘',
  taker_sell: '主动卖方 · 跨越买盘',
}

export const STATUS_LABEL = {
  running: '运行中',
  paused: '已暂停',
  stopped: '已停止',
  starting: '启动中',
  stopping: '停止中',
  error: '异常',
}
