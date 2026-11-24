import test from 'node:test'
import assert from 'node:assert/strict'
import {
  BOT_FUND_TARGETS,
  FUND_ASSET_PRECISION,
  createSubmitLock,
  describeFundingError,
  describeFundingSuccess,
  newFundingRequestId,
  resolveBotFundTarget,
  validateFundAmount,
} from './botFunding.js'

test('三个 Bot 的 ID 与账户映射固定为后端白名单', () => {
  assert.deepEqual(BOT_FUND_TARGETS, {
    maker: 'bot_maker',
    'taker-a': 'bot_taker_a',
    'taker-b': 'bot_taker_b',
  })
  assert.equal(FUND_ASSET_PRECISION.BTC, 8)
  assert.equal(FUND_ASSET_PRECISION.USDT, 10)
})

test('resolveBotFundTarget 正确解析三个 Bot 的充值目标', () => {
  assert.deepEqual(resolveBotFundTarget({ id: 'maker', name: 'Maker Bot', user_id: 'bot_maker' }), {
    botId: 'maker',
    userId: 'bot_maker',
    name: 'Maker Bot',
  })
  assert.deepEqual(resolveBotFundTarget({ id: 'taker-a', name: 'Taker Bot A', user_id: 'bot_taker_a' }), {
    botId: 'taker-a',
    userId: 'bot_taker_a',
    name: 'Taker Bot A',
  })
  assert.deepEqual(resolveBotFundTarget({ id: 'taker-b', name: 'Taker Bot B', user_id: 'bot_taker_b' }), {
    botId: 'taker-b',
    userId: 'bot_taker_b',
    name: 'Taker Bot B',
  })
})

test('resolveBotFundTarget 在 ID 未知或账户不匹配时拒绝充值', () => {
  assert.equal(resolveBotFundTarget({ id: 'unknown-bot', user_id: 'bot_maker' }), null)
  assert.equal(resolveBotFundTarget({ id: 'maker', user_id: 'test_stress' }), null)
  assert.equal(resolveBotFundTarget({ id: 'bot_maker', user_id: 'bot_maker' }), null)
  assert.equal(resolveBotFundTarget(null), null)
  assert.equal(resolveBotFundTarget(undefined), null)
  // 缺少 user_id 时按白名单账户处理（后端快照总会带 user_id，这里只是兜底）。
  assert.deepEqual(resolveBotFundTarget({ id: 'maker' }), {
    botId: 'maker',
    userId: 'bot_maker',
    name: 'maker',
  })
})

test('validateFundAmount 接受合法金额并返回规范化字符串', () => {
  assert.deepEqual(validateFundAmount('USDT', '100000'), { ok: true, amount: '100000' })
  assert.deepEqual(validateFundAmount('USDT', ' 100000.5 '), { ok: true, amount: '100000.5' })
  assert.deepEqual(validateFundAmount('USDT', '0.0000000001'), { ok: true, amount: '0.0000000001' })
  assert.deepEqual(validateFundAmount('BTC', '1'), { ok: true, amount: '1' })
  assert.deepEqual(validateFundAmount('BTC', '0.00000001'), { ok: true, amount: '0.00000001' })
  assert.deepEqual(validateFundAmount('btc', '2.5'), { ok: true, amount: '2.5' })
})

test('validateFundAmount 拒绝零值、负数与带正号', () => {
  for (const raw of ['0', '0.0', '0.00000000']) {
    const res = validateFundAmount('BTC', raw)
    assert.equal(res.ok, false, `${raw} 应被拒绝`)
    assert.match(res.error, /大于 0/)
  }
  const negative = validateFundAmount('USDT', '-1')
  assert.equal(negative.ok, false)
  assert.match(negative.error, /不能为负数/)
  const positive = validateFundAmount('USDT', '+1')
  assert.equal(positive.ok, false)
  assert.match(positive.error, /正号/)
})

test('validateFundAmount 拒绝超精度与非法格式', () => {
  const btcTooPrecise = validateFundAmount('BTC', '0.000000001')
  assert.equal(btcTooPrecise.ok, false)
  assert.match(btcTooPrecise.error, /BTC 最多支持 8 位小数/)

  const usdtTooPrecise = validateFundAmount('USDT', '0.00000000001')
  assert.equal(usdtTooPrecise.ok, false)
  assert.match(usdtTooPrecise.error, /USDT 最多支持 10 位小数/)

  for (const raw of ['1e3', '1E5', 'abc', '1.2.3', '', '   ', 'Infinity', 'NaN']) {
    const res = validateFundAmount('USDT', raw)
    assert.equal(res.ok, false, `${JSON.stringify(raw)} 应被拒绝`)
  }

  // 非字符串输入（Number）不得被接受，避免浮点参与金额。
  const numberInput = validateFundAmount('USDT', 100)
  assert.equal(numberInput.ok, false)
  assert.match(numberInput.error, /字符串/)

  const badAsset = validateFundAmount('DOGE', '1')
  assert.equal(badAsset.ok, false)
  assert.match(badAsset.error, /不支持的资产/)
})

test('newFundingRequestId 每次生成新值且符合后端字符集与长度限制', () => {
  const first = newFundingRequestId('maker')
  const second = newFundingRequestId('maker')
  assert.notEqual(first, second)
  assert.ok(first.startsWith('webfund-maker-'))
  assert.match(first, /^[A-Za-z0-9_.:-]+$/)
  assert.ok(first.length <= 128)

  const taker = newFundingRequestId('taker-a')
  assert.ok(taker.startsWith('webfund-taker-a-'))
  assert.match(taker, /^[A-Za-z0-9_.:-]+$/)
  // 非法字符被替换，保证能拼进后端 event_id。
  const weird = newFundingRequestId('a b/c')
  assert.match(weird, /^[A-Za-z0-9_.:-]+$/)
})

test('describeFundingError 按状态码给出可读中文提示', () => {
  assert.match(describeFundingError({ status: 400, message: 'amount 必须大于 0' }), /充值参数不合法/)
  assert.match(describeFundingError({ status: 401 }), /登录已失效/)
  assert.match(describeFundingError({ status: 403 }), /没有 Bot 充值管理权限/)
  assert.match(describeFundingError({ status: 409 }), /未重复入账/)
  assert.match(describeFundingError({ status: 500 }), /未产生余额变更/)
  assert.match(describeFundingError({ status: 503 }), /充值能力暂未启用/)
  assert.match(describeFundingError({ status: 0, message: '无法连接交易服务' }), /无法连接交易服务/)
  assert.match(describeFundingError({ status: 418 }), /HTTP 418/)
  assert.match(describeFundingError(null), /充值失败/)
})

test('404 区分「后端拒绝目标 Bot」与「接口路径不存在」', () => {
  // 后端明确拒绝：响应体是后端 JSON，message 带业务原因。
  const backendRejected = describeFundingError({
    status: 404,
    code: 'http_404',
    message: 'bot 不存在或不在允许充值的账户列表',
  })
  assert.match(backendRejected, /不在允许充值的账户列表/)
  assert.match(backendRejected, /bot 不存在或不在允许充值的账户列表/)

  // 传输层/开发代理问题：响应体不是后端 JSON，不能误报成白名单拒绝。
  const cases = [
    { status: 404 },
    { status: 404, code: 'http_404', message: '交易服务请求失败（HTTP 404）' },
    { status: 404, code: 'invalid_json', message: '交易服务返回了非法 JSON' },
  ]
  for (const err of cases) {
    const text = describeFundingError(err)
    assert.match(text, /充值接口路径不存在（HTTP 404）/, JSON.stringify(err))
    assert.match(text, /代理|路由/, JSON.stringify(err))
    assert.doesNotMatch(text, /不在允许充值的账户列表/, JSON.stringify(err))
  }
})

test('describeFundingSuccess 包含 Bot 名称、账户、金额与资产', () => {
  const text = describeFundingSuccess({
    name: 'Maker Bot',
    userId: 'bot_maker',
    asset: 'USDT',
    amount: '100000',
  })
  assert.match(text, /充值成功/)
  assert.match(text, /Maker Bot/)
  assert.match(text, /bot_maker/)
  assert.match(text, /100,000 USDT/)
})

test('createSubmitLock 阻止同一次充值的重复提交', () => {
  const lock = createSubmitLock()
  assert.equal(lock.isLocked(), false)
  assert.equal(lock.tryAcquire(), true)
  assert.equal(lock.isLocked(), true)
  // 提交中连续点击（包含同一 tick 的同步调用）都必须被拒绝。
  assert.equal(lock.tryAcquire(), false)
  assert.equal(lock.tryAcquire(), false)

  lock.release()
  assert.equal(lock.isLocked(), false)
  // 释放后才允许下一次提交（例如失败后原 request_id 重试）。
  assert.equal(lock.tryAcquire(), true)
})
