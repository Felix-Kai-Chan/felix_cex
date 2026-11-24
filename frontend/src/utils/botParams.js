// Bot 交易参数的字段定义与校验。
//
// 约定：
//   - 数量（BTC）与金额（USDT）一律以十进制字符串处理，绝不经过 Number，
//     避免浮点误差；
//   - 整数字段（间隔、档位、订单数、bps）用十进制整数文本校验后转成 Number；
//   - 每个角色只暴露后端允许在线修改的字段，与服务端 editableFields 保持一致。

import { countFractionDigits, decimalSign, normalizeDecimal } from './format.js'

export const QTY_DECIMALS = 8
export const USDT_DECIMALS = 2

const QTY = 'qty'
const USDT = 'usdt'
const INT = 'int'

// 参数定义：unit 用于界面显示单位，allowZero 表示该字段允许为 0。
const MAKER_FIELDS = [
  { key: 'min_buy_qty', label: '最小买入数量', unit: 'BTC', kind: QTY },
  { key: 'max_buy_qty', label: '最大买入数量', unit: 'BTC', kind: QTY },
  { key: 'min_sell_qty', label: '最小卖出数量', unit: 'BTC', kind: QTY },
  { key: 'max_sell_qty', label: '最大卖出数量', unit: 'BTC', kind: QTY },
  { key: 'max_position_base', label: 'BTC 最大持仓', unit: 'BTC', kind: QTY },
  { key: 'min_reserve_quote', label: 'USDT 最低保留余额', unit: 'USDT', kind: USDT, allowZero: true },
  { key: 'max_active_orders', label: '最大活动订单数量', unit: '个', kind: INT, min: 1, max: 64 },
  { key: 'min_order_interval_ms', label: '下单间隔', unit: 'ms', kind: INT, min: 100, max: 3600000 },
  { key: 'maker_spread_bps', label: 'Maker 价差', unit: 'bps', kind: INT, min: 1, max: 2000 },
  { key: 'maker_order_base', label: '每档挂单数量', unit: 'BTC', kind: QTY },
  { key: 'maker_levels', label: 'Maker 档位数量', unit: '档', kind: INT, min: 1, max: 10 },
]

const TAKER_BUY_FIELDS = [
  { key: 'min_buy_qty', label: '最小买入数量', unit: 'BTC', kind: QTY },
  { key: 'max_buy_qty', label: '最大买入数量', unit: 'BTC', kind: QTY },
  { key: 'max_position_base', label: 'BTC 最大持仓', unit: 'BTC', kind: QTY },
  { key: 'min_reserve_quote', label: 'USDT 最低保留余额', unit: 'USDT', kind: USDT, allowZero: true },
  { key: 'min_order_interval_ms', label: '下单间隔', unit: 'ms', kind: INT, min: 100, max: 3600000 },
  { key: 'max_active_orders', label: '最大活动订单数量', unit: '个', kind: INT, min: 1, max: 64 },
  { key: 'max_order_notional', label: '最大单笔名义金额', unit: 'USDT', kind: USDT },
  { key: 'max_price_deviation_bps', label: '最大价格偏离', unit: 'bps', kind: INT, min: 1, max: 10000 },
]

const TAKER_SELL_FIELDS = [
  { key: 'min_sell_qty', label: '最小卖出数量', unit: 'BTC', kind: QTY },
  { key: 'max_sell_qty', label: '最大卖出数量', unit: 'BTC', kind: QTY },
  { key: 'min_reserve_base', label: 'BTC 最低保留余额', unit: 'BTC', kind: QTY, allowZero: true },
  { key: 'min_order_interval_ms', label: '下单间隔', unit: 'ms', kind: INT, min: 100, max: 3600000 },
  { key: 'max_active_orders', label: '最大活动订单数量', unit: '个', kind: INT, min: 1, max: 64 },
  { key: 'max_order_notional', label: '最大单笔名义金额', unit: 'USDT', kind: USDT },
  { key: 'max_price_deviation_bps', label: '最大价格偏离', unit: 'bps', kind: INT, min: 1, max: 10000 },
]

const FIELDS_BY_ROLE = {
  maker: MAKER_FIELDS,
  taker_buy: TAKER_BUY_FIELDS,
  taker_sell: TAKER_SELL_FIELDS,
}

/**
 * 返回某个角色可编辑的字段定义。
 * @param {string} role
 * @returns {Array<object>}
 */
export function fieldsForRole(role) {
  return FIELDS_BY_ROLE[role] || []
}

/**
 * 把后端返回的 Limits 转成表单值（全部为字符串）。
 * @param {object} limits
 * @param {string} role
 * @returns {Record<string, string>}
 */
export function limitsToForm(limits, role) {
  const form = {}
  for (const field of fieldsForRole(role)) {
    const raw = limits?.[field.key]
    form[field.key] = raw === undefined || raw === null ? '' : String(raw)
  }
  return form
}

function validateDecimalField(field, value) {
  const text = typeof value === 'string' ? value.trim() : ''
  if (text === '') {
    return { error: `${field.label}不能为空` }
  }
  const normalized = normalizeDecimal(text)
  if (normalized == null) {
    return { error: `${field.label}必须是十进制数字` }
  }
  const sign = decimalSign(normalized)
  if (sign < 0) {
    return { error: `${field.label}不能为负数` }
  }
  if (sign === 0 && !field.allowZero) {
    return { error: `${field.label}必须大于 0` }
  }
  const limit = field.kind === QTY ? QTY_DECIMALS : USDT_DECIMALS
  const digits = countFractionDigits(normalized)
  if (digits == null || digits > limit) {
    return { error: `${field.label}最多 ${limit} 位小数` }
  }
  return { value: normalized }
}

function validateIntField(field, value) {
  const text = typeof value === 'string' ? value.trim() : String(value ?? '').trim()
  if (text === '') {
    return { error: `${field.label}不能为空` }
  }
  if (!/^\d+$/.test(text)) {
    return { error: `${field.label}必须是整数` }
  }
  const parsed = Number(text)
  if (!Number.isSafeInteger(parsed)) {
    return { error: `${field.label}超出安全整数范围` }
  }
  if (parsed < field.min || parsed > field.max) {
    return { error: `${field.label}必须在 ${field.min} 到 ${field.max} 之间` }
  }
  return { value: parsed }
}

function cmpDecimals(a, b) {
  // 两侧都已被 normalized 成定点字符串，用整数比较避免浮点。
  const toInt = (text) => {
    const [intPart, fracPart = ''] = String(text).split('.')
    return BigInt(`${intPart || '0'}${fracPart.padEnd(18, '0')}`)
  }
  try {
    const left = toInt(a)
    const right = toInt(b)
    if (left === right) return 0
    return left < right ? -1 : 1
  } catch {
    return 0
  }
}

/**
 * 校验表单并生成提交给后端的补丁。
 *
 * 金额/数量保持十进制字符串，整数字段转为 Number；任何一项不合法都不会返回 payload。
 *
 * @param {Record<string, string>} form
 * @param {string} role
 * @returns {{ ok: boolean, errors: Record<string, string>, payload?: Record<string, any> }}
 */
export function validateForm(form, role) {
  const fields = fieldsForRole(role)
  const errors = {}
  const payload = {}

  for (const field of fields) {
    if (field.kind === INT) {
      const result = validateIntField(field, form[field.key])
      if (result.error) {
        errors[field.key] = result.error
      } else {
        payload[field.key] = result.value
      }
      continue
    }
    const result = validateDecimalField(field, form[field.key])
    if (result.error) {
      errors[field.key] = result.error
    } else {
      payload[field.key] = result.value
    }
  }

  // 跨字段约束：最小数量不得大于最大数量。
  const pairs = [
    ['min_buy_qty', 'max_buy_qty', '最小买入数量不能大于最大买入数量'],
    ['min_sell_qty', 'max_sell_qty', '最小卖出数量不能大于最大卖出数量'],
  ]
  for (const [minKey, maxKey, message] of pairs) {
    if (errors[minKey] || errors[maxKey] || payload[minKey] == null || payload[maxKey] == null) {
      continue
    }
    if (cmpDecimals(payload[minKey], payload[maxKey]) > 0) {
      errors[minKey] = message
    }
  }

  // Maker 每档数量必须落在两侧数量区间内，否则策略永远无法挂单。
  if (role === 'maker' && payload.maker_order_base) {
    const base = payload.maker_order_base
    for (const key of ['min_buy_qty', 'min_sell_qty']) {
      if (payload[key] && !errors[key] && cmpDecimals(base, payload[key]) < 0) {
        errors.maker_order_base = '每档挂单数量不能小于最小下单数量'
      }
    }
    for (const key of ['max_buy_qty', 'max_sell_qty']) {
      if (payload[key] && !errors[key] && cmpDecimals(base, payload[key]) > 0) {
        errors.maker_order_base = '每档挂单数量不能大于最大下单数量'
      }
    }
  }

  const ok = Object.keys(errors).length === 0
  return ok ? { ok, errors, payload } : { ok, errors }
}

/**
 * 生成用于「与默认值比较」的差异字段列表（只展示被改动过的参数）。
 * @param {Record<string,string>} current
 * @param {object} defaults
 * @param {string} role
 * @returns {string[]}
 */
export function changedFields(current, defaults, role) {
  const out = []
  for (const field of fieldsForRole(role)) {
    const now = String(current[field.key] ?? '').trim()
    const def = String(defaults?.[field.key] ?? '').trim()
    if (now === '') {
      continue
    }
    const nowNorm = field.kind === INT ? now : normalizeDecimal(now) ?? now
    const defNorm = field.kind === INT ? def : normalizeDecimal(def) ?? def
    if (nowNorm !== defNorm) {
      out.push(field.key)
    }
  }
  return out
}
