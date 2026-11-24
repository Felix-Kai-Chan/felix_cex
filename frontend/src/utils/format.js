// 数字与精度格式化工具。
//
// 核心约定：
//   1. 行情服务所有价格、数量、成交额字段均为 decimal string。本模块在文本展示
//      时优先保留字符串，绝不为业务金额做 Number 转换再持久化。
//   2. 只有 Lightweight Charts 渲染需要时，才通过 toChartNumber 转成 Number。
//   3. 截断/保留小数位均在字符串层级完成，避免浮点误差。
//   4. 空值、非法字符串、null、undefined 均返回 placeholder（默认 '—'），不抛异常。
//
// 无第三方依赖，纯原生 JS。

/** 无数据时的展示占位符。 */
export const EMPTY_PLACEHOLDER = '—'

/**
 * 验证并规范化十进制数字字符串。
 *
 * @param {string | number | null | undefined} value
 * @returns {string | null} 合法时返回规范化后的十进制字符串；否则返回 null
 */
export function normalizeDecimal(value) {
  if (value === null || value === undefined) {
    return null
  }
  if (typeof value === 'number') {
    if (!Number.isFinite(value)) {
      return null
    }
    // 避免数值呈现为科学计数法（如 1e-7），导致后续正则不匹配。
    if (Math.abs(value) < 1e-6 || Math.abs(value) >= 1e21) {
      return null
    }
    value = String(value)
  }
  if (typeof value !== 'string') {
    return null
  }
  const trimmed = value.trim()
  if (trimmed === '') {
    return null
  }
  // 仅允许纯十进制：可选符号、整数部分或小数部分（不能全为 '.'），不允许科学计数法。
  if (/^[+-]?(?:\d+\.?\d*|\.\d+)$/.test(trimmed)) {
    return trimmed
  }
  return null
}

/**
 * 将仅由 0-9 组成的字符串数值加 1（整数加法，支持进位）。
 *
 * @param {string} digitsStr
 * @returns {string}
 */
function incrementDigitsString(digitsStr) {
  const arr = digitsStr.split('')
  let i = arr.length - 1
  while (i >= 0) {
    if (arr[i] === '9') {
      arr[i] = '0'
      i -= 1
    } else {
      // 直接取 ASCII 码值 +1，避免把数字字符转成 Number。
      arr[i] = String(arr[i].charCodeAt(0) - 48 + 1)
      break
    }
  }
  if (i < 0) {
    arr.unshift('1')
  }
  return arr.join('')
}

/**
 * 去除整数部分前导零，保留至少一位。
 *
 * @param {string} intPart
 * @returns {string}
 */
function stripLeadingZeros(intPart) {
  const stripped = intPart.replace(/^0+(?=\d)/, '')
  return stripped === '' ? '0' : stripped
}

/**
 * 对十进制字符串按小数位做“四舍五入”，返回新的十进制字符串（不引入浮点）。
 *
 * @param {string} dec 规范化后的十进制字符串（可能含符号，可能以 '.' 开头）
 * @param {number} digits 保留的小数位数，>=0；为 null 时不做截断
 * @returns {string} 保留指定小数位后的字符串；若 digits 为 null，原样返回
 */
export function roundDecimalString(dec, digits) {
  if (digits == null || digits < 0) {
    return dec
  }

  let sign = ''
  let body = dec
  if (body[0] === '+' || body[0] === '-') {
    if (body[0] === '-') sign = '-'
    body = body.slice(1)
  }

  // 若以 '.' 开头，补零到整数部分，统一处理；若没有小数点，视为整数。
  if (body[0] === '.') body = '0' + body
  if (!body.includes('.')) body = body + '.0'

  const [intPart, fracPart] = body.split('.')

  // 小数位不超过目标位数，无需四舍五入（补零由 formatDecimal 按 fixed 处理）。
  if (fracPart.length <= digits) {
    return sign + intPart + (fracPart ? '.' + fracPart : '')
  }

  const keptFrac = fracPart.slice(0, digits)
  const firstDropped = fracPart[digits]

  let combined = stripLeadingZeros(intPart + keptFrac)

  // 四舍五入（half-up）：被丢弃部分首位 >= 5 则进位
  if (firstDropped >= '5') {
    combined = incrementDigitsString(combined)
  }

  let newInt
  let newFrac = ''
  if (digits === 0) {
    newInt = combined
  } else {
    const padded = combined.padStart(digits + 1, '0')
    newInt = stripLeadingZeros(padded.slice(0, padded.length - digits))
    newFrac = padded.slice(padded.length - digits)
  }

  const tail = newFrac ? '.' + newFrac : ''
  return sign + newInt + tail
}

/**
 * 将十进制字符串格式化为可读文本（千位分隔符 + 可选小数位）。
 *
 * @param {string | number | null | undefined} value
 * @param {object} [options]
 * @param {number|null} [options.fractionDigits] 保留小数位数；null 时保留原有小数位，不补零
 * @param {boolean} [options.fixed] fractionDigits 设置时，是否补齐到指定位数（不足补 0）
 * @param {boolean} [options.group] 是否给整数部分加千位分隔符（逗号）
 * @param {string} [options.placeholder] 无效或空值时的展示内容，默认 '—'
 * @returns {string} 格式化后的文本；无效值返回 placeholder
 */
export function formatDecimal(value, { fractionDigits = null, fixed = false, group = true, placeholder = EMPTY_PLACEHOLDER } = {}) {
  const normalized = normalizeDecimal(value)
  if (normalized == null) {
    return placeholder
  }

  const rounded = roundDecimalString(normalized, fractionDigits)

  let sign = ''
  let body = rounded
  if (body[0] === '-') {
    sign = '-'
    body = body.slice(1)
  }

  let intPart
  let fracPart = ''
  if (body.includes('.')) {
    ;[intPart, fracPart] = body.split('.')
  } else {
    intPart = body
  }

  // 当 fixed 且 fractionDigits 明确时，补齐末尾零；不足则补零，满足固定小数位展示。
  if (fixed && fractionDigits != null) {
    fracPart = fracPart.padEnd(fractionDigits, '0')
  }

  if (group) {
    intPart = stripLeadingZeros(intPart).replace(/\B(?=(\d{3})+(?!\d))/g, ',')
  }

  const fracText = fracPart && fracPart !== '0' ? '.' + fracPart : ''
  return sign + intPart + fracText
}

/**
 * 盘口价格展示：按交易对展示精度缩短尾随零，但绝不做四舍五入。
 *
 * 为什么不用 formatDecimal 的 fractionDigits：它内部调用 roundDecimalString 做 half-up
 * 四舍五入，对「买一价」这类行情原值来说等于把精度不足的数据伪装成精确值。
 * 本函数只允许丢弃尾随零：
 *   - 小数位不超过 maxFractionDigits：原样保留（不补零、不丢有效位）；
 *   - 超出部分全是 0：视为可安全丢弃的尾随零，截到 maxFractionDigits；
 *   - 超出部分含非零位：说明价格实际精度高于展示精度，保留完整原始小数位。
 *
 * @param {string | number | null | undefined} value
 * @param {number} maxFractionDigits 展示精度，必须是非负整数；非法配置退化为保留原始精度
 * @param {object} [options]
 * @param {string} [options.placeholder] 无效或空值时的展示内容，默认 '—'
 * @returns {string}
 */
export function formatBookPrice(value, maxFractionDigits, { placeholder = EMPTY_PLACEHOLDER } = {}) {
  if (!Number.isInteger(maxFractionDigits) || maxFractionDigits < 0) {
    return formatPrice(value, { placeholder })
  }

  const normalized = normalizeDecimal(value)
  if (normalized == null) {
    return placeholder
  }

  let sign = ''
  let body = normalized
  if (body[0] === '+' || body[0] === '-') {
    if (body[0] === '-') sign = '-'
    body = body.slice(1)
  }
  if (body[0] === '.') body = '0' + body

  const dotIndex = body.indexOf('.')
  const intPartRaw = dotIndex === -1 ? body : body.slice(0, dotIndex)
  const fracRaw = dotIndex === -1 ? '' : body.slice(dotIndex + 1)

  let frac = fracRaw
  if (fracRaw.length > maxFractionDigits && fracRaw.slice(maxFractionDigits).replace(/0+$/, '') === '') {
    frac = fracRaw.slice(0, maxFractionDigits)
  }

  const intPart = stripLeadingZeros(intPartRaw).replace(/\B(?=(\d{3})+(?!\d))/g, ',')
  const fracText = frac && frac !== '0' ? '.' + frac : ''
  return sign + intPart + fracText
}

/**
 * 价格展示：保留原始精度（不做截断），仅做千位分隔。无效值显示 placeholder。
 *
 * @param {string | number | null | undefined} value
 * @param {object} [options] 同 formatDecimal
 * @returns {string}
 */
export function formatPrice(value, options = {}) {
  return formatDecimal(value, { fixed: false, ...options })
}

/**
 * 数量展示：保留原始精度，仅做千位分隔。
 *
 * @param {string | number | null | undefined} value
 * @param {object} [options] 同 formatDecimal
 * @returns {string}
 */
export function formatQuantity(value, options = {}) {
  return formatDecimal(value, { fixed: false, ...options })
}

/**
 * 金额展示：与价格同属业务文本，保留原始精度，仅做千位分隔。
 *
 * @param {string | number | null | undefined} value
 * @param {object} [options] 同 formatDecimal
 * @returns {string}
 */
export function formatAmount(value, options = {}) {
  return formatDecimal(value, { fixed: false, ...options })
}

/**
 * 将十进制字符串安全转换为 Number，仅供 Lightweight Charts 图表渲染使用。
 * 此处是全模块中唯一允许对业务数值做 Number 转换的地方，且结果不用于计算持久化。
 *
 * @param {string | number | null | undefined} value
 * @returns {number | null} 合法时返回 Number；无效值返回 null
 */
export function toChartNumber(value) {
  const normalized = normalizeDecimal(value)
  if (normalized == null) {
    return null
  }
  const num = Number(normalized)
  return Number.isFinite(num) ? num : null
}

/**
 * 将后端 RFC3339 时间字符串解析为毫秒时间戳，用于「新数据不被旧数据覆盖」的比较。
 * 解析失败返回 null（调用方据此按「无时间」处理）。不伪造任何时间。
 *
 * @param {string | null | undefined} value
 * @returns {number | null}
 */
export function timestampMs(value) {
  if (typeof value !== 'string' || value.trim() === '') {
    return null
  }
  const ms = Date.parse(value)
  return Number.isFinite(ms) ? ms : null
}

function splitDecimalParts(dec) {
  const dot = dec.indexOf('.')
  if (dot === -1) {
    return [dec, '']
  }
  return [dec.slice(0, dot), dec.slice(dot + 1)]
}

function stripLeadingZerosText(intPart) {
  const stripped = intPart.replace(/^0+/, '')
  return stripped === '' ? '0' : stripped
}

/**
 * 比较两个非负十进制字符串，返回 -1 / 0 / 1。纯字符串比较，不经过 Number。
 * 仅用于前端防御性排序（例如盘口档位），不参与任何业务金额计算。
 * 无效值排在有效值之前（-1）。
 *
 * @param {string | number | null | undefined} a
 * @param {string | number | null | undefined} b
 * @returns {-1 | 0 | 1}
 */
export function compareDecimal(a, b) {
  const na = normalizeDecimal(a)
  const nb = normalizeDecimal(b)
  if (na == null || nb == null) {
    if (na == null && nb == null) return 0
    return na == null ? -1 : 1
  }

  const [ai, af] = splitDecimalParts(na)
  const [bi, bf] = splitDecimalParts(nb)
  const aiText = stripLeadingZerosText(ai)
  const biText = stripLeadingZerosText(bi)

  if (aiText.length !== biText.length) {
    return aiText.length < biText.length ? -1 : 1
  }
  if (aiText !== biText) {
    return aiText < biText ? -1 : 1
  }

  const maxLen = Math.max(af.length, bf.length)
  for (let i = 0; i < maxLen; i += 1) {
    const ca = i < af.length ? af[i] : '0'
    const cb = i < bf.length ? bf[i] : '0'
    if (ca !== cb) {
      return ca < cb ? -1 : 1
    }
  }
  return 0
}

/**
 * 两个非负十进制字符串相加，返回字符串（纯字符串进位，不经过浮点）。
 * 用于订单簿「累计数量」等展示聚合；任何一项无效时回退到另一项。
 * 负数不支持（行情价格/数量均非负），遇到负号返回 null。
 * 需要支持负数时使用 subDecimalStrings（a - b）。
 *
 * @param {string | null | undefined} a
 * @param {string | null | undefined} b
 * @returns {string | null}
 */
export function addDecimalStrings(a, b) {
  const na = normalizeDecimal(a)
  const nb = normalizeDecimal(b)
  if (na == null && nb == null) {
    return null
  }
  if (na == null) {
    return nb
  }
  if (nb == null) {
    return na
  }
  if (na.startsWith('-') || nb.startsWith('-')) {
    return null
  }

  const [ai, af] = splitDecimalParts(na)
  const [bi, bf] = splitDecimalParts(nb)
  const scale = Math.max(af.length, bf.length)
  const aFrac = af.padEnd(scale, '0')
  const bFrac = bf.padEnd(scale, '0')

  const aDigitsText = stripLeadingZerosText(ai) + aFrac
  const bDigitsText = stripLeadingZerosText(bi) + bFrac
  const len = Math.max(aDigitsText.length, bDigitsText.length)
  const ad = aDigitsText.padStart(len, '0')
  const bd = bDigitsText.padStart(len, '0')

  let carry = 0
  const out = new Array(len)
  for (let i = len - 1; i >= 0; i -= 1) {
    const sum = ad.charCodeAt(i) - 48 + (bd.charCodeAt(i) - 48) + carry
    out[i] = String(sum % 10)
    carry = sum >= 10 ? 1 : 0
  }
  if (carry) {
    out.unshift('1')
  }
  const digits = out.join('')

  if (scale === 0) {
    return stripLeadingZerosText(digits)
  }
  const intPart = digits.length > scale ? digits.slice(0, digits.length - scale) : '0'
  const fracPart = digits.slice(digits.length - scale)
  return `${stripLeadingZerosText(intPart)}.${fracPart}`
}

// ============================================================================
// 有符号十进制字符串整数运算
//
// 以下全部实现基于「符号 + 纯数字串 + 小数位数」的逐位运算：
//   - 不使用 Number / parseFloat / 浮点乘除参与业务金额；
//   - 逐位运算使用 charCodeAt 直接取 ASCII 数字值，不经过 Number 转换；
//   - 结果统一去掉多余的尾随零，零值统一返回 '0'（不带符号、不带小数点）。
// 这是交易路径（下单价格/数量、预估金额、仓位百分比、已成交量）的唯一计算入口。
// ============================================================================

// 把规范化后的十进制字符串拆为符号、整数部分（已去前导零）与小数部分。
function parseSignedParts(dec) {
  let sign = 1
  let body = dec
  if (body[0] === '+') {
    body = body.slice(1)
  } else if (body[0] === '-') {
    sign = -1
    body = body.slice(1)
  }
  if (body[0] === '.') {
    body = '0' + body
  }
  const dot = body.indexOf('.')
  if (dot === -1) {
    return { sign, intPart: stripLeadingZerosText(body), fracPart: '' }
  }
  return {
    sign,
    intPart: stripLeadingZerosText(body.slice(0, dot)),
    fracPart: body.slice(dot + 1),
  }
}

// 去掉纯数字串的前导零；全零返回 '0'。
function normalizeDigits(digits) {
  const trimmed = digits.replace(/^0+/, '')
  return trimmed === '' ? '0' : trimmed
}

// 比较两个已去前导零的非负整数数字串，返回 -1 / 0 / 1。
function compareDigits(a, b) {
  if (a.length !== b.length) {
    return a.length < b.length ? -1 : 1
  }
  if (a === b) {
    return 0
  }
  return a < b ? -1 : 1
}

// 非负整数数字串相加。
function addDigits(a, b) {
  const len = Math.max(a.length, b.length)
  const x = a.padStart(len, '0')
  const y = b.padStart(len, '0')
  const out = new Array(len)
  let carry = 0
  for (let i = len - 1; i >= 0; i -= 1) {
    const sum = x.charCodeAt(i) - 48 + (y.charCodeAt(i) - 48) + carry
    out[i] = String(sum % 10)
    carry = sum >= 10 ? 1 : 0
  }
  if (carry) {
    out.unshift('1')
  }
  return out.join('')
}

// 非负整数数字串相减，要求 a >= b。
function subtractDigits(a, b) {
  const len = a.length
  const y = b.padStart(len, '0')
  const out = new Array(len)
  let borrow = 0
  for (let i = len - 1; i >= 0; i -= 1) {
    let diff = a.charCodeAt(i) - 48 - (y.charCodeAt(i) - 48) - borrow
    if (diff < 0) {
      diff += 10
      borrow = 1
    } else {
      borrow = 0
    }
    out[i] = String(diff)
  }
  return out.join('')
}

// 非负整数数字串相乘（竖式累加 + 进位）。
function multiplyDigits(a, b) {
  if (a === '0' || b === '0') {
    return '0'
  }
  const acc = new Array(a.length + b.length).fill(0)
  for (let i = a.length - 1; i >= 0; i -= 1) {
    const ai = a.charCodeAt(i) - 48
    for (let j = b.length - 1; j >= 0; j -= 1) {
      acc[i + j + 1] += ai * (b.charCodeAt(j) - 48)
    }
  }
  for (let k = acc.length - 1; k > 0; k -= 1) {
    const carry = Math.floor(acc[k] / 10)
    acc[k] %= 10
    acc[k - 1] += carry
  }
  return normalizeDigits(acc.join(''))
}

// 非负整数数字串整除（长除法，向零截断），返回商的数字串。
function divideDigits(numerator, denominator) {
  const num = normalizeDigits(numerator)
  const den = normalizeDigits(denominator)
  if (den === '0') {
    return null
  }
  if (compareDigits(num, den) < 0) {
    return '0'
  }
  let quotient = ''
  let remainder = '0'
  for (let i = 0; i < num.length; i += 1) {
    remainder = normalizeDigits(remainder + num[i])
    let digit = 0
    while (compareDigits(remainder, den) >= 0) {
      // subtractDigits 返回未去前导零的数字串，必须规范化后再比较，
      // 否则 '06' 这类结果会被当成长度更大的数而陷入死循环。
      remainder = normalizeDigits(subtractDigits(remainder, den))
      digit += 1
    }
    quotient += String(digit)
  }
  return normalizeDigits(quotient)
}

// 去掉数字串末尾 n 位（等价于整除 10^n）。
function dropDigitsRight(digits, n) {
  if (n <= 0) {
    return digits
  }
  if (digits.length <= n) {
    return '0'
  }
  return digits.slice(0, digits.length - n)
}

// 把「符号 + 数字串 + 小数位数」还原为规范化十进制字符串。
function formatDigits(sign, digits, scale) {
  const magnitude = normalizeDigits(digits)
  if (magnitude === '0') {
    return '0'
  }
  const prefix = sign < 0 ? '-' : ''
  if (scale === 0) {
    return prefix + magnitude
  }
  const padded = magnitude.padStart(scale + 1, '0')
  const intPart = padded.slice(0, padded.length - scale)
  const fracPart = padded.slice(padded.length - scale).replace(/0+$/, '')
  return fracPart === '' ? prefix + intPart : `${prefix}${intPart}.${fracPart}`
}

/**
 * 十进制字符串相减：返回 a - b（支持负数、支持任意顺序）。
 * 纯字符串逐位运算，不经过 Number / 浮点。
 *
 * @param {string | null | undefined} a
 * @param {string | null | undefined} b
 * @returns {string | null} 规范化结果；任一参数非法时返回 null
 */
export function subDecimalStrings(a, b) {
  const na = normalizeDecimal(a)
  const nb = normalizeDecimal(b)
  if (na == null || nb == null) {
    return null
  }

  const pa = parseSignedParts(na)
  const pb = parseSignedParts(nb)
  const scale = Math.max(pa.fracPart.length, pb.fracPart.length)
  const ad = normalizeDigits(pa.intPart + pa.fracPart.padEnd(scale, '0'))
  const bd = normalizeDigits(pb.intPart + pb.fracPart.padEnd(scale, '0'))

  // a - b 等价于 a + (-b)：先按符号是否相同决定相加还是相减。
  const signA = pa.sign
  const signB = -pb.sign
  if (signA === signB) {
    return formatDigits(signA, addDigits(ad, bd), scale)
  }
  const cmp = compareDigits(ad, bd)
  if (cmp === 0) {
    return '0'
  }
  if (cmp > 0) {
    return formatDigits(signA, subtractDigits(ad, bd), scale)
  }
  return formatDigits(signB, subtractDigits(bd, ad), scale)
}

/**
 * 十进制字符串相乘：返回 a × b。
 * 用于「预估金额 = 价格 × 数量」等业务计算，结果精确到输入精度之和。
 *
 * @param {string | null | undefined} a
 * @param {string | null | undefined} b
 * @returns {string | null} 规范化结果；任一参数非法时返回 null
 */
export function mulDecimalStrings(a, b) {
  const na = normalizeDecimal(a)
  const nb = normalizeDecimal(b)
  if (na == null || nb == null) {
    return null
  }

  const pa = parseSignedParts(na)
  const pb = parseSignedParts(nb)
  const scale = pa.fracPart.length + pb.fracPart.length
  const ad = normalizeDigits(pa.intPart + pa.fracPart)
  const bd = normalizeDigits(pb.intPart + pb.fracPart)

  return formatDigits(pa.sign * pb.sign, multiplyDigits(ad, bd), scale)
}

/**
 * 十进制字符串除法：返回 a ÷ b，结果向零截断到指定小数位。
 *
 * 用于「最大可买数量 = 可用 USDT ÷ 价格」等必须避免超买的场景：
 * 一律截断而不是四舍五入，保证算出来的数量不会超过可用资金。
 *
 * @param {string | null | undefined} a 被除数
 * @param {string | null | undefined} b 除数（不可为 0）
 * @param {{ fractionDigits?: number }} [options] fractionDigits 结果最多保留的小数位，默认 8
 * @returns {string | null} 规范化结果；参数非法或除零时返回 null
 */
export function divDecimalStrings(a, b, { fractionDigits = 8 } = {}) {
  const na = normalizeDecimal(a)
  const nb = normalizeDecimal(b)
  if (na == null || nb == null || fractionDigits == null || fractionDigits < 0) {
    return null
  }

  const pa = parseSignedParts(na)
  const pb = parseSignedParts(nb)
  const dividendDigits = normalizeDigits(pa.intPart + pa.fracPart)
  const divisorDigits = normalizeDigits(pb.intPart + pb.fracPart)
  if (divisorDigits === '0') {
    return null
  }

  // a ÷ b × 10^fd = dividend × 10^(fd + scaleB - scaleA) ÷ divisor
  const shift = fractionDigits + pb.fracPart.length - pa.fracPart.length
  const numerator = shift >= 0 ? dividendDigits + '0'.repeat(shift) : dropDigitsRight(dividendDigits, -shift)
  const quotient = divideDigits(numerator, divisorDigits)
  if (quotient == null) {
    return null
  }
  return formatDigits(pa.sign * pb.sign, quotient, fractionDigits)
}

/**
 * 十进制字符串除以一个正整数（仓位百分比等场景）。
 *
 * divisor 只作为「份数」使用（例如 2、4、100），不是业务金额；
 * 业务金额一律以十进制字符串传入，且不参与 Number 运算。
 *
 * @param {string | null | undefined} value 被除数
 * @param {number | string} divisor 正整数
 * @param {{ fractionDigits?: number }} [options] fractionDigits 结果最多保留的小数位，默认 8
 * @returns {string | null}
 */
export function divDecimalStringByInt(value, divisor, { fractionDigits = 8 } = {}) {
  const normalized = normalizeDecimal(value)
  if (normalized == null) {
    return null
  }

  let divisorText
  if (typeof divisor === 'number') {
    if (!Number.isInteger(divisor) || divisor <= 0) {
      return null
    }
    divisorText = String(divisor)
  } else if (typeof divisor === 'string') {
    const parsed = normalizeDecimal(divisor)
    if (parsed == null || parsed.includes('.') || parsed.startsWith('-')) {
      return null
    }
    divisorText = parsed
  } else {
    return null
  }

  return divDecimalStrings(normalized, divisorText, { fractionDigits })
}

/**
 * 向零截断十进制字符串到指定小数位（不四舍五入）。
 *
 * @param {string | null | undefined} value
 * @param {number} digits 保留的小数位数，>= 0
 * @returns {string | null}
 */
export function truncateDecimalString(value, digits) {
  const normalized = normalizeDecimal(value)
  if (normalized == null || digits == null || digits < 0) {
    return null
  }
  const parts = parseSignedParts(normalized)
  if (parts.fracPart.length <= digits) {
    return formatDigits(parts.sign, normalizeDigits(parts.intPart + parts.fracPart), parts.fracPart.length)
  }
  const kept = parts.fracPart.slice(0, digits)
  return formatDigits(parts.sign, normalizeDigits(parts.intPart + kept), digits)
}

/**
 * 判断十进制字符串的符号：正数 1、零 0、负数 -1。纯字符串判断，不经过 Number。
 *
 * @param {string | null | undefined} value
 * @returns {-1 | 0 | 1}
 */
export function decimalSign(value) {
  const normalized = normalizeDecimal(value)
  if (normalized == null) {
    return 0
  }
  let body = normalized
  let negative = false
  if (body[0] === '+') {
    body = body.slice(1)
  } else if (body[0] === '-') {
    negative = true
    body = body.slice(1)
  }
  if (normalizeDigits(body.replace('.', '')) === '0') {
    return 0
  }
  return negative ? -1 : 1
}

/**
 * 统计十进制字符串的小数位数（用于前端精度校验，例如价格最多 2 位、数量最多 8 位）。
 *
 * @param {string | null | undefined} value
 * @returns {number | null} 非法值返回 null
 */
export function countFractionDigits(value) {
  const normalized = normalizeDecimal(value)
  if (normalized == null) {
    return null
  }
  const dot = normalized.indexOf('.')
  return dot === -1 ? 0 : normalized.length - dot - 1
}

function pad2(value) {
  return value < 10 ? `0${value}` : String(value)
}

/**
 * 把毫秒时间戳格式化为 `YYYY-MM-DD HH:mm:ss`（本地时区）。
 * 仅用于时间展示，与金额计算无关。
 *
 * @param {number | null | undefined} ms
 * @returns {string} 非法值返回 placeholder
 */
export function formatDateTimeMs(ms) {
  if (typeof ms !== 'number' || !Number.isFinite(ms)) {
    return EMPTY_PLACEHOLDER
  }
  const date = new Date(ms)
  return `${date.getFullYear()}-${pad2(date.getMonth() + 1)}-${pad2(date.getDate())} ${pad2(
    date.getHours()
  )}:${pad2(date.getMinutes())}:${pad2(date.getSeconds())}`
}

/**
 * 把后端时间字符串（RFC3339）格式化为 `YYYY-MM-DD HH:mm:ss`。
 *
 * @param {string | null | undefined} value
 * @returns {string} 非法值返回 placeholder
 */
export function formatDateTime(value) {
  const ms = timestampMs(value)
  if (ms === null) {
    return EMPTY_PLACEHOLDER
  }
  return formatDateTimeMs(ms)
}
