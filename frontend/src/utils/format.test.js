// 十进制字符串运算精度测试。
//
// 运行：npm test（node --test）
//
// 关注点：
//   1. 结果必须与手算一致，不出现浮点误差（例如 0.1 + 0.2、0.1 × 0.2）；
//   2. 负数、零值、尾随零、精度边界必须正确；
//   3. 资金路径上的乘除一律截断/精确，不做隐式 Number 转换。

import test from 'node:test'
import assert from 'node:assert/strict'

import {
  addDecimalStrings,
  subDecimalStrings,
  mulDecimalStrings,
  divDecimalStrings,
  divDecimalStringByInt,
  truncateDecimalString,
  decimalSign,
  countFractionDigits,
  compareDecimal,
  formatDecimal,
  formatPrice,
  formatBookPrice,
  normalizeDecimal,
} from './format.js'

test('subDecimalStrings 精确相减（无浮点误差）', () => {
  assert.equal(subDecimalStrings('0.3', '0.1'), '0.2')
  assert.equal(subDecimalStrings('1', '0.00000001'), '0.99999999')
  assert.equal(subDecimalStrings('68410.50', '68410.50'), '0')
  assert.equal(subDecimalStrings('0.25', '0.04'), '0.21')
})

test('subDecimalStrings 支持负数与任意顺序', () => {
  assert.equal(subDecimalStrings('0.1', '0.3'), '-0.2')
  assert.equal(subDecimalStrings('-1.5', '-2.5'), '1')
  assert.equal(subDecimalStrings('-1.5', '1.5'), '-3')
  assert.equal(subDecimalStrings('2.5', '-1.5'), '4')
  assert.equal(subDecimalStrings('-0.5', '-0.5'), '0')
})

test('subDecimalStrings 处理尾随零与不同小数位', () => {
  assert.equal(subDecimalStrings('1.500', '0.5'), '1')
  assert.equal(subDecimalStrings('100.00000000', '0.00000001'), '99.99999999')
  assert.equal(subDecimalStrings('0.10', '0.10'), '0')
})

test('subDecimalStrings 参数非法时返回 null', () => {
  assert.equal(subDecimalStrings('abc', '1'), null)
  assert.equal(subDecimalStrings(null, '1'), null)
  assert.equal(subDecimalStrings('1e5', '1'), null)
})

test('mulDecimalStrings 精确相乘（无浮点误差）', () => {
  assert.equal(mulDecimalStrings('68410.50', '0.25'), '17102.625')
  assert.equal(mulDecimalStrings('0.1', '0.2'), '0.02')
  assert.equal(mulDecimalStrings('1.10', '2.20'), '2.42')
  assert.equal(mulDecimalStrings('0.00000001', '100000000'), '1')
})

test('mulDecimalStrings 处理零值与负数', () => {
  assert.equal(mulDecimalStrings('0', '123.456'), '0')
  assert.equal(mulDecimalStrings('123.456', '0'), '0')
  assert.equal(mulDecimalStrings('-1.5', '2'), '-3')
  assert.equal(mulDecimalStrings('-1.5', '-2'), '3')
  assert.equal(mulDecimalStrings('0.00', '9'), '0')
})

test('mulDecimalStrings 保持大数精度', () => {
  assert.equal(mulDecimalStrings('92233720368547758.07', '1'), '92233720368547758.07')
  assert.equal(mulDecimalStrings('92233720368.54775807', '100000000'), '9223372036854775807')
})

test('divDecimalStrings 向零截断', () => {
  assert.equal(divDecimalStrings('1', '3', { fractionDigits: 8 }), '0.33333333')
  assert.equal(divDecimalStrings('17102.625', '68410.50', { fractionDigits: 8 }), '0.25')
  assert.equal(divDecimalStrings('2', '3', { fractionDigits: 0 }), '0')
  assert.equal(divDecimalStrings('10', '4', { fractionDigits: 2 }), '2.5')
})

test('divDecimalStrings 除零与非法参数返回 null', () => {
  assert.equal(divDecimalStrings('1', '0'), null)
  assert.equal(divDecimalStrings('1', '0.0'), null)
  assert.equal(divDecimalStrings('x', '2'), null)
  assert.equal(divDecimalStrings('1', '2', { fractionDigits: -1 }), null)
})

test('divDecimalStrings 支持负数', () => {
  assert.equal(divDecimalStrings('-3', '2', { fractionDigits: 4 }), '-1.5')
  assert.equal(divDecimalStrings('3', '-2', { fractionDigits: 4 }), '-1.5')
  assert.equal(divDecimalStrings('-3', '-2', { fractionDigits: 4 }), '1.5')
})

test('divDecimalStringByInt 用于仓位百分比', () => {
  assert.equal(divDecimalStringByInt('100.5', 2), '50.25')
  assert.equal(divDecimalStringByInt('1', 3, { fractionDigits: 4 }), '0.3333')
  assert.equal(divDecimalStringByInt('96420.5', 4, { fractionDigits: 8 }), '24105.125')
  // 低于最小精度时截断为 0，绝不四舍五入成 0.00000001 而超出可用余额。
  assert.equal(divDecimalStringByInt('0.00000001', 2, { fractionDigits: 8 }), '0')
})

test('divDecimalStringByInt 拒绝非法除数', () => {
  assert.equal(divDecimalStringByInt('10', 0), null)
  assert.equal(divDecimalStringByInt('10', -2), null)
  assert.equal(divDecimalStringByInt('10', 2.5), null)
  assert.equal(divDecimalStringByInt('10', '0'), null)
  assert.equal(divDecimalStringByInt('10', '2.5'), null)
})

test('truncateDecimalString 截断而不是四舍五入', () => {
  assert.equal(truncateDecimalString('0.123456789', 8), '0.12345678')
  assert.equal(truncateDecimalString('-0.129', 2), '-0.12')
  assert.equal(truncateDecimalString('0.999', 2), '0.99')
  assert.equal(truncateDecimalString('1.5', 4), '1.5')
  assert.equal(truncateDecimalString('12.75', 0), '12')
  assert.equal(truncateDecimalString('0.5', 0), '0')
})

test('decimalSign 纯字符串判断符号', () => {
  assert.equal(decimalSign('0.00000001'), 1)
  assert.equal(decimalSign('-0.00000001'), -1)
  assert.equal(decimalSign('0'), 0)
  assert.equal(decimalSign('0.00'), 0)
  assert.equal(decimalSign('-0.000'), 0)
  assert.equal(decimalSign(null), 0)
  assert.equal(decimalSign('abc'), 0)
})

test('countFractionDigits 统计小数位', () => {
  assert.equal(countFractionDigits('68410.50'), 2)
  assert.equal(countFractionDigits('68410'), 0)
  assert.equal(countFractionDigits('0.00000001'), 8)
  assert.equal(countFractionDigits(''), null)
})

test('compareDecimal 与减法结果一致', () => {
  const cases = [
    ['68410.50', '68410.5'],
    ['0.00000001', '0.00000002'],
    ['100', '99.99999999'],
    ['0', '0.00000001'],
  ]
  for (const [a, b] of cases) {
    const diff = subDecimalStrings(a, b)
    const expected = decimalSign(diff)
    assert.equal(compareDecimal(a, b), expected, `${a} vs ${b}`)
  }
})

test('资金计算链路：价格 × 数量 - 已成交量', () => {
  const price = '68410.50'
  const amount = '0.05000000'
  const remaining = '0.03000000'

  const notional = mulDecimalStrings(price, amount)
  assert.equal(notional, '3420.525')

  const filled = subDecimalStrings(amount, remaining)
  assert.equal(filled, '0.02')

  // 已成交金额不得出现浮点尾数。
  assert.equal(mulDecimalStrings(price, filled), '1368.21')
})

test('仓位百分比：可用 ÷ 价格 不会超过可用资金', () => {
  const available = '96420.50'
  const price = '68410.50'
  const maxQty = divDecimalStrings(available, price, { fractionDigits: 8 })

  // 用截断后的数量反算冻结金额，必须 <= 可用余额。
  const freeze = mulDecimalStrings(price, maxQty)
  assert.ok(compareDecimal(freeze, available) <= 0, `freeze=${freeze} available=${available}`)
})

test('formatDecimal 仍然只做展示层格式化', () => {
  assert.equal(formatDecimal('17102.625', { fractionDigits: 2 }), '17,102.63')
  assert.equal(formatDecimal('17102.625', { fractionDigits: 2, fixed: true }), '17,102.63')
  assert.equal(formatDecimal('0', { fractionDigits: 2, fixed: true }), '0.00')
  assert.equal(formatDecimal('0.00000001', { fractionDigits: 8 }), '0.00000001')
})

test('formatBookPrice 只丢弃尾随零，不做四舍五入', () => {
  // BTC/USDT 外部盘口常见原值：尾随零可安全丢弃，展示为两位小数。
  assert.equal(formatBookPrice('60283.16000000', 2), '60,283.16')
  assert.equal(formatBookPrice('60283.17000000', 2), '60,283.17')
  // 原值本身就是两位小数：保持原样，不补零、不截断。
  assert.equal(formatBookPrice('60283.16', 2), '60,283.16')
  // 小数位少于展示精度：保留原始位数，不补零。
  assert.equal(formatBookPrice('60283.1', 2), '60,283.1')
  // 整数值：不补小数位。
  assert.equal(formatBookPrice('60283', 2), '60,283')
  // 带千位分隔的展示文本不是合法入参（接口只给裸 decimal string）。
  assert.equal(formatBookPrice('60,283.16', 2), '—')
  // 前导零：去掉。
  assert.equal(formatBookPrice('060283.16000000', 2), '60,283.16')
  // 小数位超过展示精度且被丢弃部分含非零位：保留完整原始小数位，不四舍五入。
  assert.equal(formatBookPrice('60283.165', 2), '60,283.165')
  assert.equal(formatBookPrice('60283.16000001', 2), '60,283.16000001')
  // 零值。
  assert.equal(formatBookPrice('0', 2), '0')
  // 无效值返回占位符。
  assert.equal(formatBookPrice('', 2), '—')
  assert.equal(formatBookPrice(null, 2), '—')
  assert.equal(formatBookPrice('abc', 2), '—')
  // 非法精度配置退化为保留原始精度，不擅自截断。
  assert.equal(formatBookPrice('60283.16000000', null), '60,283.16000000')
})

test('normalizeDecimal 拒绝科学计数法与非法字符', () => {
  assert.equal(normalizeDecimal('1e5'), null)
  assert.equal(normalizeDecimal('1.2.3'), null)
  assert.equal(normalizeDecimal(' 12.5 '), '12.5')
})

test('addDecimalStrings 保持原有非负语义', () => {
  assert.equal(addDecimalStrings('0.1', '0.2'), '0.3')
  // 既有实现保留位数对齐后的尾随零（订单簿累计数量依赖该行为），此处只锁定契约。
  assert.equal(addDecimalStrings('0.00000001', '0.00000009'), '0.00000010')
  assert.equal(addDecimalStrings('-1', '2'), null)
})
