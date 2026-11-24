import test from 'node:test'
import assert from 'node:assert/strict'

// 用最小 window/localStorage/fetch 桩验证 Bot API 请求层契约：
// 请求路径、方法、Authorization 头都必须符合后端路由与认证要求。

const store = new Map()
globalThis.window = {
  localStorage: {
    getItem: (key) => (store.has(key) ? store.get(key) : null),
    setItem: (key, value) => store.set(key, String(value)),
    removeItem: (key) => store.delete(key),
  },
  dispatchEvent: () => {},
}

const calls = []
globalThis.fetch = async (url, options) => {
  calls.push({ url, options })
  return {
    status: 200,
    ok: true,
    text: async () => JSON.stringify({ halted: false, bots: [] }),
  }
}

store.set('felix.auth.token', 'test-token')
store.set('felix.auth.user_id', 'demo_user')

const api = await import('./bot.js')

test('listBots 读取后端真实状态并携带令牌', async () => {
  calls.length = 0
  const res = await api.listBots()
  assert.equal(calls.length, 1)
  assert.equal(calls[0].url, '/api/v1/bots')
  assert.equal(calls[0].options.method, 'GET')
  assert.equal(calls[0].options.headers.Authorization, 'Bearer test-token')
  assert.deepEqual(res, { halted: false, bots: [] })
})

test('startBot 使用 POST 调用真实控制接口', async () => {
  calls.length = 0
  await api.startBot('taker-a')
  assert.equal(calls[0].url, '/api/v1/bots/taker-a/start')
  assert.equal(calls[0].options.method, 'POST')
})

test('pause / resume / stop 路由正确', async () => {
  calls.length = 0
  await api.pauseBot('maker')
  await api.resumeBot('maker')
  await api.stopBot('maker')
  assert.deepEqual(
    calls.map((c) => `${c.options.method} ${c.url}`),
    [
      'POST /api/v1/bots/maker/pause',
      'POST /api/v1/bots/maker/resume',
      'POST /api/v1/bots/maker/stop',
    ]
  )
})

test('全局紧急停止与解除使用独立前缀', async () => {
  calls.length = 0
  await api.stopAllBots()
  await api.clearHalt()
  assert.deepEqual(
    calls.map((c) => c.url),
    ['/api/v1/bot-control/stop-all', '/api/v1/bot-control/clear-halt']
  )
})

test('Bot ID 会被 URL 编码', async () => {
  calls.length = 0
  await api.startBot('a b/c')
  assert.equal(calls[0].url, '/api/v1/bots/a%20b%2Fc/start')
})
