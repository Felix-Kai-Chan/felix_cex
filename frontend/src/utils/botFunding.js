// BotCenter 充值（管理端）相关的纯逻辑工具。
//
// 设计边界：
//   - 本模块不含任何 fetch / React，只做「映射、校验、request_id 生成、错误文案归一化」；
//   - 金额一律以十进制字符串处理，绝不用 Number / parseFloat 参与资金计算；
//   - Bot ID 与账户 ID 的映射固定为后端白名单，前端不得自行扩大。

import { countFractionDigits, decimalSign, formatAmount, normalizeDecimal } from './format.js'

/**
 * 运行时 Bot ID → 目标账户 user_id。
 * 必须与后端白名单（bot_maker / bot_taker_a / bot_taker_b）保持一致。
 */
export const BOT_FUND_TARGETS = {
  maker: 'bot_maker',
  'taker-a': 'bot_taker_a',
  'taker-b': 'bot_taker_b',
}

/** 允许充值的资产（顺序即弹窗中的展示顺序）。 */
export const FUND_ASSETS = ['USDT', 'BTC']

/** 资产小数位上限，与后端 money 包精度一致：BTC 1e-8、USDT 1e-10。 */
export const FUND_ASSET_PRECISION = { BTC: 8, USDT: 10 }

/** 充值说明长度上限（后端 Ledger 描述列宽 128，预留前缀与操作人信息）。 */
export const FUND_DESCRIPTION_MAX_LEN = 64

/**
 * 解析某个 Bot 的充值目标。
 * 只有「运行时 ID 在白名单内」且「账户 ID 与白名单一致（或未提供）」时才允许充值，
 * 避免把资金打到错误的账户。
 *
 * @param {{ id?: string, name?: string, user_id?: string } | null | undefined} bot
 * @returns {{ botId: string, userId: string, name: string } | null}
 */
export function resolveBotFundTarget(bot) {
  const botId = typeof bot?.id === 'string' ? bot.id.trim() : ''
  const expectedUserID = BOT_FUND_TARGETS[botId]
  if (!expectedUserID) {
    return null
  }
  const actualUserID = typeof bot?.user_id === 'string' ? bot.user_id.trim() : ''
  if (actualUserID && actualUserID !== expectedUserID) {
    // 后端 Bot 身份被改名：宁可禁止充值，也不能把钱打进另一个账户。
    return null
  }
  const name = typeof bot?.name === 'string' && bot.name.trim() ? bot.name.trim() : botId
  return { botId, userId: expectedUserID, name }
}

/**
 * 校验充值金额（十进制字符串）。
 *
 * 规则：必须是字符串、非空、非负、大于 0、不使用科学计数法、小数位不超过资产精度。
 * 成功时返回规范化后的字符串，可直接作为请求体 amount 提交。
 *
 * @param {string} asset
 * @param {unknown} raw
 * @returns {{ ok: true, amount: string } | { ok: false, error: string }}
 */
export function validateFundAmount(asset, raw) {
  const precision = FUND_ASSET_PRECISION[String(asset || '').toUpperCase()]
  if (!precision) {
    return { ok: false, error: '不支持的资产' }
  }
  if (typeof raw !== 'string') {
    return { ok: false, error: '金额必须是十进制字符串' }
  }
  const trimmed = raw.trim()
  if (trimmed === '') {
    return { ok: false, error: '请输入充值金额' }
  }
  if (trimmed.startsWith('+')) {
    return { ok: false, error: '金额不能带正号，请直接输入数字' }
  }
  // normalizeDecimal 只接受纯十进制，会自动拒绝科学计数法与非法字符。
  const normalized = normalizeDecimal(trimmed)
  if (normalized == null) {
    return { ok: false, error: '金额格式非法：只支持十进制数字，不支持科学计数法' }
  }
  const sign = decimalSign(normalized)
  if (sign < 0) {
    return { ok: false, error: '金额不能为负数' }
  }
  if (sign === 0) {
    return { ok: false, error: '金额必须大于 0' }
  }
  const fractionDigits = countFractionDigits(normalized)
  if (fractionDigits == null) {
    return { ok: false, error: '金额格式非法' }
  }
  if (fractionDigits > precision) {
    return { ok: false, error: `${String(asset).toUpperCase()} 最多支持 ${precision} 位小数` }
  }
  return { ok: true, amount: normalized }
}

/**
 * 生成一笔充值操作的 request_id。
 *
 * 幂等约定：
 *   - 每次「用户主动开始的新充值」生成一个新 ID；
 *   - 提交失败后原样重试必须沿用同一个 ID（由弹窗持有，不在这里重新生成）；
 *   - 收到 409 时不得自动换 ID 重试。
 *
 * @param {string} botId
 * @returns {string}
 */
export function newFundingRequestId(botId) {
  const random = randomToken()
  const id = `webfund-${sanitizeTokenPart(botId)}-${Date.now()}-${random}`
  // 后端限制 request_id 最多 128 字节，且只允许字母、数字与 _ - . :
  return id.slice(0, 128)
}

function randomToken() {
  const cryptoObj = globalThis.crypto
  if (cryptoObj && typeof cryptoObj.randomUUID === 'function') {
    try {
      return cryptoObj.randomUUID()
    } catch {
      /* 降级到下面的实现 */
    }
  }
  return Math.random().toString(36).slice(2, 10) + Date.now().toString(36)
}

function sanitizeTokenPart(value) {
  return String(value || 'bot')
    .trim()
    .replace(/[^A-Za-z0-9_.:-]/g, '-')
}

/**
 * 创建一个「一次性提交锁」，用于防止同一笔充值被重复提交。
 *
 * 为什么不用 React 的 submitting 状态：setState 是异步的，同一事件循环内的连续点击
 * 可能在状态生效前都通过校验。这里用同步的布尔锁，配合 UI 禁用形成双保险。
 *
 * @returns {{ tryAcquire: () => boolean, release: () => void, isLocked: () => boolean }}
 */
export function createSubmitLock() {
  let locked = false
  return {
    tryAcquire() {
      if (locked) {
        return false
      }
      locked = true
      return true
    },
    release() {
      locked = false
    },
    isLocked() {
      return locked
    },
  }
}

/**
 * 判断 404 的 message 是否只是前端/传输层自己生成、而非后端返回的业务信息。
 *
 * trade.js 在响应体为空或不是 JSON 时（例如开发服务器、网关返回的 404 页面）
 * 会生成自己的文案，并带上 invalid_json 之类的 code。这类 404 说明「接口路径
 * 没有真正到达交易 API」，与「Bot 不在充值白名单」是完全不同的问题。
 *
 * @param {{ code?: string } | null | undefined} err
 * @param {string} raw
 * @returns {boolean}
 */
function isTransportLocalMessage(err, raw) {
  if (err?.code === 'invalid_json') {
    return true
  }
  if (!raw) {
    return true
  }
  if (raw === '交易服务返回了非法 JSON') {
    return true
  }
  return /^交易服务请求失败（HTTP \d+）$/.test(raw)
}

/**
 * 把充值请求错误归一化为可直接展示的中文文案。
 * 只根据 HTTP 状态码与后端原始信息判断，不猜测成功。
 *
 * @param {{ status?: number, code?: string, message?: string } | null | undefined} err
 * @returns {string}
 */
export function describeFundingError(err) {
  const status = typeof err?.status === 'number' ? err.status : 0
  const raw = typeof err?.message === 'string' ? err.message.trim() : ''
  switch (status) {
    case 0:
      return `充值失败：${raw || '无法连接交易服务，请检查网络后重试'}`
    case 400:
      return raw ? `充值参数不合法：${raw}` : '充值参数不合法，请检查资产与金额'
    case 401:
      return '登录已失效，请重新登录后再充值'
    case 403:
      return '当前账户没有 Bot 充值管理权限（需后端配置 ADMIN_USER_IDS）'
    case 404:
      // 404 有两种完全不同的含义，不能混为一谈：
      //   1) 后端明确拒绝（响应体带业务错误）→ 目标 Bot 不在充值白名单；
      //   2) 前端/代理/路由层没有这个路径（响应体不是后端 JSON）→ 请求没到 API。
      if (isTransportLocalMessage(err, raw)) {
        return '充值接口路径不存在（HTTP 404）：开发代理可能未转发 /api/v1/admin，或后端未注册该路由；本次未产生任何资金变更'
      }
      return `该 Bot 不在允许充值的账户列表：${raw}`
    case 409:
      return '该 request_id 已提交过，本次未重复入账，请先核对余额'
    case 500:
      return '充值失败：后端资金事务未完成，未产生余额变更，请稍后重试'
    case 503:
      return '充值能力暂未启用，请确认后端已正确初始化'
    default:
      return raw || `充值失败（HTTP ${status || '未知'}）`
  }
}

/**
 * 充值成功的展示文案：金额按千位分隔展示，资产与目标账户显式写明。
 *
 * @param {{ name: string, userId: string, asset: string, amount: string, balance?: object }} params
 * @returns {string}
 */
export function describeFundingSuccess({ name, userId, asset, amount }) {
  return `充值成功：${name}（${userId}）已入账 ${formatAmount(amount)} ${asset}`
}
