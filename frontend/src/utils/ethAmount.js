// ETH 金额换算（纯字符串 / BigInt，绝不经过 Number）。
//
// 后端约定：1 ETH = 100,000,000（1e8）内部单位，1 内部单位 = 1e10 wei。
// 因此前端可接受的输入必须能精确落到 1e-8 ETH，否则 Indexer 会记为
// PRECISION_UNSUPPORTED，这里必须提前拦住，而不是四舍五入。

export const ETH_DECIMALS = 8
export const WEI_PER_ETH = 10n ** 18n
export const WEI_PER_INTERNAL_UNIT = 10n ** BigInt(18 - ETH_DECIMALS)

/**
 * 把 ETH 十进制字符串解析为内部单位与 wei。
 *
 * 接受："1"、"0.1"、"0.00000001"、"0012.5"（前导零归一化）
 * 拒绝：""、"."、"+1"、"-1"、"1e-8"、"0"、"0.000"、"0.123456789"（超过 8 位小数）、Number 入参
 *
 * @param {unknown} value
 * @returns {{ units: bigint, wei: bigint, weiHex: string } | null} 非法输入返回 null
 */
export function parseETHAmount(value) {
  if (typeof value !== 'string') {
    return null
  }
  const text = value.trim()
  const match = /^(\d+)(?:\.(\d+))?$/.exec(text)
  if (!match) {
    return null
  }
  const fraction = match[2] ?? ''
  if (fraction.length > ETH_DECIMALS) {
    return null
  }
  const wholeUnits = BigInt(match[1]) * 10n ** BigInt(ETH_DECIMALS)
  const fractionUnits = fraction ? BigInt(fraction.padEnd(ETH_DECIMALS, '0')) : 0n
  const units = wholeUnits + fractionUnits
  if (units <= 0n) {
    return null
  }
  const wei = units * WEI_PER_INTERNAL_UNIT
  return { units, wei, weiHex: `0x${wei.toString(16)}` }
}

/**
 * 面向表单的校验：返回可直接展示的错误文案，合法时返回空字符串。
 * @param {unknown} value
 * @param {{ requirePositive?: boolean }} [options]
 */
export function validateETHAmount(value, { requirePositive = true } = {}) {
  const text = typeof value === 'string' ? value.trim() : ''
  if (!text) {
    return '请输入充值金额'
  }
  if (/[eE]/.test(text)) {
    return '不支持科学计数法，请使用普通小数格式'
  }
  if (/^[+-]/.test(text)) {
    return '金额必须为正数'
  }
  if (text.includes('.')) {
    const fraction = text.slice(text.indexOf('.') + 1)
    if (fraction.length > ETH_DECIMALS) {
      return `最多支持 ${ETH_DECIMALS} 位小数（ETH 内部精度为 1e-${ETH_DECIMALS}）`
    }
  }
  const parsed = parseETHAmount(text)
  if (!parsed) {
    return '金额格式非法'
  }
  if (requirePositive && parsed.units <= 0n) {
    return '充值金额必须大于 0'
  }
  return ''
}
