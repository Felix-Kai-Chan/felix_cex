import test from 'node:test'
import assert from 'node:assert/strict'

// 用最小 window/localStorage/fetch 桩验证 Bot 充值 API 的请求契约：
// 路径、方法、认证头、请求体字段，以及后端错误状态码的透传。

const store = new Map()
globalThis.window = {
  localStorage: {
    getItem: (key) => (store.has(key) ? store.get(key) : null),
    setItem: (key, value) => store.set(key, String(value)),
    removeItem: (key) => store.delete(key),
  },
  dispatchEvent: () => {},
}

if (typeof globalThis.Event === 'undefined') {
  globalThis.Event = class Event {
    constructor(type) {
      this.type = type
    }
  }
}

const calls = []
let nextResponse = { status: 200, body: {} }

globalThis.fetch = async (url, options) => {
  calls.push({ url, options })
  const spec = nextResponse
  return {
    status: spec.status,
    ok: spec.status >= 200 && spec.status < 300,
    text: async () => (spec.body === undefined ? '' : JSON.stringify(spec.body)),
  }
}

store.set('felix.auth.token', 'admin-token')
store.set('felix.auth.user_id', 'test_stress')
store.set('felix.auth.expires_at', '2099-01-01T00:00:00Z')

const botApi = await import('./bot.js')
const { TradeApiError } = await import('./trade.js')

const fundedBody = {
  status: 'funded',
  bot_id: 'maker',
  user_id: 'bot_maker',
  asset: 'USDT',
  amount: '100000',
  request_id: 'webfund-maker-001',
  event_id: 'deposit:botfund:bot_maker:webfund-maker-001',
  balance: { available: '100000', frozen: '0', total: '100000' },
}

test('fundBot 使用正确的路径、方法、令牌与请求体字段', async () => {
  calls.length = 0
  nextResponse = { status: 200, body: fundedBody }

  const result = await botApi.fundBot('maker', {
    asset: 'USDT',
    amount: '100000',
    requestID: 'webfund-maker-001',
    description: 'Demo funding',
  })

  assert.equal(calls.length, 1)
  const [call] = calls
  assert.equal(call.url, '/api/v1/admin/bots/maker/fund')
  assert.equal(call.options.method, 'POST')
  assert.equal(call.options.headers.Authorization, 'Bearer admin-token')
  assert.equal(call.options.headers['Content-Type'], 'application/json')

  const body = JSON.parse(call.options.body)
  assert.deepEqual(body, {
    asset: 'USDT',
    amount: '100000',
    request_id: 'webfund-maker-001',
    description: 'Demo funding',
  })
  // 目标账户由后端白名单决定，前端不得传 user_id。
  assert.equal('user_id' in body, false)
  // 金额必须是字符串。
  assert.equal(typeof body.amount, 'string')

  assert.equal(result.status, 'funded')
  assert.equal(result.user_id, 'bot_maker')
  assert.equal(result.event_id, fundedBody.event_id)
})

test('fundBot 的三个 Bot ID 都落在管理端充值路径上', async () => {
  const expected = {
    maker: '/api/v1/admin/bots/maker/fund',
    'taker-a': '/api/v1/admin/bots/taker-a/fund',
    'taker-b': '/api/v1/admin/bots/taker-b/fund',
  }
  for (const [botId, url] of Object.entries(expected)) {
    calls.length = 0
    nextResponse = { status: 200, body: { ...fundedBody, bot_id: botId } }
    await botApi.fundBot(botId, { asset: 'BTC', amount: '1', requestID: `req-${botId}` })
    assert.equal(calls[0].url, url, `${botId} 路径不正确`)
  }
})

test('fundBot 对 botId 做 URL 编码', async () => {
  calls.length = 0
  nextResponse = { status: 200, body: fundedBody }
  await botApi.fundBot('a b/c', { asset: 'USDT', amount: '1', requestID: 'req-encode' })
  assert.equal(calls[0].url, '/api/v1/admin/bots/a%20b%2Fc/fund')
})

test('fundBot 同一 request_id 重试时原样发送（由后端去重）', async () => {
  calls.length = 0
  nextResponse = { status: 500, body: { error: '内部错误' } }
  await assert.rejects(() => botApi.fundBot('maker', { asset: 'USDT', amount: '1', requestID: 'same-id' }))
  nextResponse = { status: 200, body: fundedBody }
  await botApi.fundBot('maker', { asset: 'USDT', amount: '1', requestID: 'same-id' })

  const ids = calls.map((c) => JSON.parse(c.options.body).request_id)
  assert.deepEqual(ids, ['same-id', 'same-id'])
})

test('403 透传后端权限错误，且不清理登录态', async () => {
  calls.length = 0
  nextResponse = { status: 403, body: { error: '需要管理员权限' } }

  await assert.rejects(
    () => botApi.fundBot('maker', { asset: 'USDT', amount: '1', requestID: 'req-403' }),
    (err) => {
      assert.ok(err instanceof TradeApiError)
      assert.equal(err.status, 403)
      assert.equal(err.message, '需要管理员权限')
      return true
    }
  )
  assert.equal(store.get('felix.auth.token'), 'admin-token')
})

test('403 管理员功能未启用时同样透传', async () => {
  nextResponse = { status: 403, body: { error: '管理接口未启用：服务端未配置管理员身份' } }
  await assert.rejects(
    () => botApi.fundBot('maker', { asset: 'USDT', amount: '1', requestID: 'req-403b' }),
    (err) => {
      assert.equal(err.status, 403)
      assert.match(err.message, /未启用/)
      return true
    }
  )
})

test('400 参数错误透传后端信息', async () => {
  nextResponse = { status: 400, body: { error: 'USDT 最多支持 10 位小数' } }
  await assert.rejects(
    () => botApi.fundBot('maker', { asset: 'USDT', amount: '0.00000000001', requestID: 'req-400' }),
    (err) => {
      assert.equal(err.status, 400)
      assert.match(err.message, /10 位小数/)
      return true
    }
  )
})

test('404 Bot 不在白名单时透传', async () => {
  nextResponse = { status: 404, body: { error: 'bot 不存在或不在允许充值的账户列表' } }
  await assert.rejects(
    () => botApi.fundBot('unknown', { asset: 'USDT', amount: '1', requestID: 'req-404' }),
    (err) => {
      assert.equal(err.status, 404)
      return true
    }
  )
})

test('409 重复 request_id 透传且不登出、不自动重试', async () => {
  calls.length = 0
  nextResponse = {
    status: 409,
    body: { status: 'duplicate', error: 'request_id 已用于该 Bot 的充值，本次未重复入账' },
  }
  await assert.rejects(
    () => botApi.fundBot('maker', { asset: 'USDT', amount: '1', requestID: 'dup-id' }),
    (err) => {
      assert.equal(err.status, 409)
      assert.match(err.message, /未重复入账/)
      return true
    }
  )
  assert.equal(calls.length, 1, '409 之后不得自动发起第二次请求')
  assert.equal(store.get('felix.auth.token'), 'admin-token')
})

test('500 与 503 状态码透传', async () => {
  for (const status of [500, 503]) {
    nextResponse = { status, body: { error: `status ${status}` } }
    await assert.rejects(
      () => botApi.fundBot('maker', { asset: 'USDT', amount: '1', requestID: `req-${status}` }),
      (err) => {
        assert.equal(err.status, status)
        return true
      }
    )
  }
})

test('401 触发既有会话清理（已登录请求）', async () => {
  nextResponse = { status: 401, body: { error: '访问令牌无效或已过期' } }
  await assert.rejects(
    () => botApi.fundBot('maker', { asset: 'USDT', amount: '1', requestID: 'req-401' }),
    (err) => {
      assert.equal(err.status, 401)
      return true
    }
  )
  assert.equal(store.size, 0, '401 后应清理本地会话')
})

test('原有 Bot 控制 API 未被改动', async () => {
  calls.length = 0
  nextResponse = { status: 200, body: { message: 'ok' } }
  await botApi.startBot('maker')
  await botApi.pauseBot('maker')
  await botApi.resumeBot('maker')
  await botApi.stopBot('maker')
  assert.deepEqual(
    calls.map((c) => `${c.options.method} ${c.url}`),
    [
      'POST /api/v1/bots/maker/start',
      'POST /api/v1/bots/maker/pause',
      'POST /api/v1/bots/maker/resume',
      'POST /api/v1/bots/maker/stop',
    ]
  )
})
