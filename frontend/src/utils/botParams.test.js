import test from 'node:test'
import assert from 'node:assert/strict'
import {
  changedFields,
  fieldsForRole,
  limitsToForm,
  validateForm,
} from './botParams.js'

const MAKER_LIMITS = {
  min_buy_qty: '0.01',
  max_buy_qty: '0.05',
  min_sell_qty: '0.01',
  max_sell_qty: '0.05',
  max_position_base: '2.50',
  min_reserve_quote: '0',
  max_active_orders: 4,
  min_order_interval_ms: 1500,
  maker_spread_bps: 20,
  maker_order_base: '0.01',
  maker_levels: 1,
}

const TAKER_BUY_LIMITS = {
  min_buy_qty: '0.01',
  max_buy_qty: '0.02',
  max_position_base: '1.00',
  min_reserve_quote: '0',
  min_order_interval_ms: 1500,
  max_active_orders: 1,
  max_order_notional: '5000',
  max_price_deviation_bps: 300,
}

const TAKER_SELL_LIMITS = {
  min_sell_qty: '0.01',
  max_sell_qty: '0.02',
  min_reserve_base: '0',
  min_order_interval_ms: 1500,
  max_active_orders: 1,
  max_order_notional: '5000',
  max_price_deviation_bps: 300,
}

test('每个角色只暴露适用的参数', () => {
  assert.deepEqual(
    fieldsForRole('maker').map((f) => f.key),
    [
      'min_buy_qty',
      'max_buy_qty',
      'min_sell_qty',
      'max_sell_qty',
      'max_position_base',
      'min_reserve_quote',
      'max_active_orders',
      'min_order_interval_ms',
      'maker_spread_bps',
      'maker_order_base',
      'maker_levels',
    ]
  )
  const buyKeys = fieldsForRole('taker_buy').map((f) => f.key)
  assert.ok(!buyKeys.includes('maker_spread_bps'))
  assert.ok(!buyKeys.includes('min_sell_qty'))
  assert.ok(!buyKeys.includes('min_reserve_base'))
  const sellKeys = fieldsForRole('taker_sell').map((f) => f.key)
  assert.ok(sellKeys.includes('min_reserve_base'))
  assert.ok(!sellKeys.includes('min_reserve_quote'))
  assert.ok(!sellKeys.includes('max_position_base'))
  assert.deepEqual(fieldsForRole('unknown-role'), [])
})

test('limitsToForm 把后端值统一转成字符串', () => {
  const form = limitsToForm(MAKER_LIMITS, 'maker')
  assert.equal(form.max_position_base, '2.50')
  assert.equal(form.max_active_orders, '4')
  assert.equal(form.maker_levels, '1')
  // 缺失字段填空串，避免 undefined 进入输入框。
  assert.equal(limitsToForm({}, 'maker').min_buy_qty, '')
})

test('validateForm 接受合法配置并保持十进制字符串', () => {
  const result = validateForm(limitsToForm(MAKER_LIMITS, 'maker'), 'maker')
  assert.equal(result.ok, true)
  assert.equal(result.payload.min_buy_qty, '0.01')
  assert.equal(result.payload.maker_order_base, '0.01')
  // 整数字段转成 Number，金额/数量保持字符串。
  assert.equal(typeof result.payload.max_active_orders, 'number')
  assert.equal(result.payload.max_active_orders, 4)
  assert.equal(typeof result.payload.min_reserve_quote, 'string')
})

test('validateForm 拒绝负数、NaN、Infinity 与空值', () => {
  const negative = { ...limitsToForm(MAKER_LIMITS, 'maker'), min_buy_qty: '-0.01' }
  assert.equal(validateForm(negative, 'maker').ok, false)
  assert.ok(validateForm(negative, 'maker').errors.min_buy_qty)

  for (const bad of ['NaN', 'Infinity', '-Infinity', 'abc', '']) {
    const form = { ...limitsToForm(MAKER_LIMITS, 'maker'), max_buy_qty: bad }
    const result = validateForm(form, 'maker')
    assert.equal(result.ok, false, `${bad} 应被拒绝`)
    assert.ok(result.errors.max_buy_qty)
    assert.equal(result.payload, undefined)
  }
})

test('validateForm 校验小数位精度', () => {
  const tooPrecise = { ...limitsToForm(TAKER_BUY_LIMITS, 'taker_buy'), min_buy_qty: '0.000000001' }
  const result = validateForm(tooPrecise, 'taker_buy')
  assert.equal(result.ok, false)
  assert.match(result.errors.min_buy_qty, /8 位小数/)

  const usdtPrecise = {
    ...limitsToForm(TAKER_BUY_LIMITS, 'taker_buy'),
    max_order_notional: '1000.123',
  }
  assert.equal(validateForm(usdtPrecise, 'taker_buy').ok, false)
})

test('validateForm 拒绝最小数量大于最大数量', () => {
  const form = {
    ...limitsToForm(MAKER_LIMITS, 'maker'),
    min_buy_qty: '0.05',
    max_buy_qty: '0.01',
  }
  const result = validateForm(form, 'maker')
  assert.equal(result.ok, false)
  assert.match(result.errors.min_buy_qty, /不能大于/)

  const sellForm = {
    ...limitsToForm(TAKER_SELL_LIMITS, 'taker_sell'),
    min_sell_qty: '0.03',
    max_sell_qty: '0.02',
  }
  assert.equal(validateForm(sellForm, 'taker_sell').ok, false)
})

test('validateForm 校验 Maker 每档数量必须落在区间内', () => {
  const tooSmall = {
    ...limitsToForm(MAKER_LIMITS, 'maker'),
    maker_order_base: '0.001',
  }
  const result = validateForm(tooSmall, 'maker')
  assert.equal(result.ok, false)
  assert.ok(result.errors.maker_order_base)

  const tooLarge = {
    ...limitsToForm(MAKER_LIMITS, 'maker'),
    maker_order_base: '0.2',
  }
  assert.equal(validateForm(tooLarge, 'maker').ok, false)
})

test('validateForm 校验整数范围', () => {
  const zeroOrders = { ...limitsToForm(MAKER_LIMITS, 'maker'), max_active_orders: '0' }
  assert.equal(validateForm(zeroOrders, 'maker').ok, false)

  const fractional = { ...limitsToForm(MAKER_LIMITS, 'maker'), maker_levels: '1.5' }
  assert.equal(validateForm(fractional, 'maker').ok, false)

  const tooManyLevels = { ...limitsToForm(MAKER_LIMITS, 'maker'), maker_levels: '50' }
  assert.equal(validateForm(tooManyLevels, 'maker').ok, false)
})

test('validateForm 允许储备参数为 0，但拒绝持仓为 0', () => {
  const zeroReserve = { ...limitsToForm(TAKER_BUY_LIMITS, 'taker_buy'), min_reserve_quote: '0' }
  assert.equal(validateForm(zeroReserve, 'taker_buy').ok, true)

  const zeroPosition = { ...limitsToForm(TAKER_BUY_LIMITS, 'taker_buy'), max_position_base: '0' }
  assert.equal(validateForm(zeroPosition, 'taker_buy').ok, false)
})

test('changedFields 只列出与默认值不同的参数', () => {
  const form = limitsToForm(MAKER_LIMITS, 'maker')
  assert.deepEqual(changedFields(form, MAKER_LIMITS, 'maker'), [])

  const modified = { ...form, max_position_base: '3.00' }
  assert.deepEqual(changedFields(modified, MAKER_LIMITS, 'maker'), ['max_position_base'])
})
