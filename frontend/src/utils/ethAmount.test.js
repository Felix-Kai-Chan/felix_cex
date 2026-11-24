import { describe, test } from 'node:test'
import assert from 'node:assert'
import { parseETHAmount, validateETHAmount } from '../utils/ethAmount.js'

describe('parseETHAmount', () => {
  test('接受普通 ETH 小数并精确换算为 wei', () => {
    const r = parseETHAmount('1.25')
    assert.ok(r)
    assert.strictEqual(r.units.toString(), '125000000')
    assert.strictEqual(r.weiHex, '0x1158e460913d0000') // 1.25e18 wei
  })

  test('最小 ETH 单位 1e-8 换算为 1 内部单位', () => {
    const r = parseETHAmount('0.00000001')
    assert.ok(r)
    assert.strictEqual(r.units.toString(), '1')
  })

  test('前导零与整数输入', () => {
    assert.strictEqual(parseETHAmount('0012.5').units.toString(), '1250000000')
    assert.strictEqual(parseETHAmount('5').units.toString(), '500000000')
  })

  test('超过 8 位小数被拒绝', () => {
    assert.strictEqual(parseETHAmount('0.000000001'), null)
  })

  test('科学计数法、符号、零、空值、负数均被拒绝', () => {
    assert.strictEqual(parseETHAmount('1e-8'), null)
    assert.strictEqual(parseETHAmount('+1'), null)
    assert.strictEqual(parseETHAmount('-1'), null)
    assert.strictEqual(parseETHAmount('0'), null)
    assert.strictEqual(parseETHAmount(''), null)
    assert.strictEqual(parseETHAmount('0.000'), null)
    assert.strictEqual(parseETHAmount(null), null)
    assert.strictEqual(parseETHAmount(1), null)
  })

  test('非法字符被拒绝', () => {
    assert.strictEqual(parseETHAmount('abc'), null)
    assert.strictEqual(parseETHAmount('1.2.3'), null)
  })
})

describe('validateETHAmount', () => {
  test('合法金额不报错', () => {
    assert.strictEqual(validateETHAmount('0.1'), '')
    assert.strictEqual(validateETHAmount('123456789'), '')
  })

  test('空值与科学计数法', () => {
    assert.strictEqual(validateETHAmount(''), '请输入充值金额')
    assert.strictEqual(validateETHAmount('1e-8'), '不支持科学计数法，请使用普通小数格式')
  })

  test('超过 8 位小数', () => {
    assert.strictEqual(validateETHAmount('0.123456789'), '最多支持 8 位小数（ETH 内部精度为 1e-8）')
  })
})
