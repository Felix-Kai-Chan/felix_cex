import test from 'node:test'
import assert from 'node:assert/strict'

// 用最小 window/localStorage/fetch 桩验证交易请求层的错误语义：
//   · 登录接口（auth:false）401 不能被当成「令牌过期」
//   · 受保护接口 401 才清理会话并广播 UNAUTHORIZED_EVENT
//   · 403 / 网络错误不能误判为令牌过期

const store = new Map()
const events = []
globalThis.window = {
  localStorage: {
    getItem: (key) => (store.has(key) ? store.get(key) : null),
    setItem: (key, value) => store.set(key, String(value)),
    removeItem: (key) => store.delete(key),
  },
  dispatchEvent: (event) => events.push(event.type),
}

if (typeof globalThis.Event === 'undefined') {
  globalThis.Event = class Event {
    constructor(type) {
      this.type = type
    }
  }
}

const calls = []
let nextResponse = null

globalThis.fetch = async (url, options) => {
  calls.push({ url, options })
  const spec = typeof nextResponse === 'function' ? nextResponse(url, options) : nextResponse
  if (spec instanceof Error) {
    throw spec
  }
  const headers = new Map()
  if (spec.contentType) {
    headers.set('content-type', String(spec.contentType).toLowerCase())
  }
  return {
    status: spec.status,
    ok: spec.status >= 200 && spec.status < 300,
    headers: { get: (name) => headers.get(String(name).toLowerCase()) ?? null },
    text: async () => {
      if (spec.raw !== undefined) return spec.raw
      return spec.body === undefined ? '' : JSON.stringify(spec.body)
    },
  }
}

const trade = await import('./trade.js')

function loginOk() {
  nextResponse = {
    status: 200,
    body: { token: 'tok', token_type: 'Bearer', expires_at: '2099-01-01T00:00:00Z', user_id: 'u-1' },
  }
}

function seedSession() {
  store.clear()
  store.set('felix.auth.token', 'live-token')
  store.set('felix.auth.user_id', 'u-1')
  store.set('felix.auth.expires_at', '2099-01-01T00:00:00Z')
}

test('login 使用 POST + username/password 且不携带 Authorization', async () => {
  calls.length = 0
  seedSession()
  loginOk()
  const body = await trade.login({ username: ' demo ', password: 'p' })
  assert.equal(calls.length, 1)
  assert.equal(calls[0].url, '/api/v1/auth/login')
  assert.equal(calls[0].options.method, 'POST')
  assert.equal(calls[0].options.headers.Authorization, undefined)
  assert.deepEqual(JSON.parse(calls[0].options.body), { username: ' demo ', password: 'p' })
  assert.equal(body.user_id, 'u-1')
})

test('登录接口 401 展示后端真实错误，且不清理已有会话、不广播未授权', async () => {
  calls.length = 0
  events.length = 0
  seedSession()
  nextResponse = { status: 401, body: { error: '用户名或密码错误' } }

  await assert.rejects(
    () => trade.login({ username: 'test_stress', password: 'bad' }),
    (err) => {
      assert.equal(err.status, 401)
      assert.equal(err.message, '用户名或密码错误')
      assert.equal(err.code.startsWith('login_'), true)
      return true
    }
  )
  // 会话必须原样保留，事件不得广播。
  assert.equal(store.get('felix.auth.token'), 'live-token')
  assert.deepEqual(events, [])
})

test('受保护接口 401 清理会话、广播 UNAUTHORIZED_EVENT 并提示重新登录', async () => {
  calls.length = 0
  events.length = 0
  seedSession()
  nextResponse = { status: 401, body: { error: '访问令牌无效或已过期' } }

  await assert.rejects(
    () => trade.getBalance('USDT'),
    (err) => {
      assert.equal(err.status, 401)
      assert.equal(err.code, 'unauthorized')
      assert.equal(err.message, '登录已过期，请重新登录')
      return true
    }
  )
  assert.equal(store.size, 0)
  assert.deepEqual(events, ['felix:unauthorized'])
})

test('403 不被误判为令牌过期，会话保留', async () => {
  calls.length = 0
  events.length = 0
  seedSession()
  nextResponse = { status: 403, body: { error: '没有权限执行该操作' } }

  await assert.rejects(
    () => trade.listOrders({ limit: 10 }),
    (err) => {
      assert.equal(err.status, 403)
      assert.notEqual(err.code, 'unauthorized')
      assert.equal(err.message, '没有权限执行该操作')
      return true
    }
  )
  assert.equal(store.get('felix.auth.token'), 'live-token')
  assert.deepEqual(events, [])
})

test('500 错误保留后端语义，会话保留', async () => {
  seedSession()
  events.length = 0
  nextResponse = { status: 500, body: { error: '内部错误' } }

  await assert.rejects(
    () => trade.listTrades({ limit: 10 }),
    (err) => {
      assert.equal(err.status, 500)
      assert.equal(err.message, '内部错误')
      assert.notEqual(err.code, 'unauthorized')
      return true
    }
  )
  assert.equal(store.get('felix.auth.token'), 'live-token')
  assert.deepEqual(events, [])
})

test('网络错误归一化为 network_error，不触发未授权处理', async () => {
  seedSession()
  events.length = 0
  nextResponse = new Error('ECONNREFUSED')

  await assert.rejects(
    () => trade.getLedger(),
    (err) => {
      assert.equal(err.status, 0)
      assert.equal(err.code, 'network_error')
      assert.equal(err.message, '无法连接交易服务')
      return true
    }
  )
  assert.equal(store.get('felix.auth.token'), 'live-token')
  assert.deepEqual(events, [])
})

test('无本地会话时受保护请求直接报未登录，不发请求', async () => {
  calls.length = 0
  store.clear()
  nextResponse = { status: 200, body: {} }

  await assert.rejects(
    () => trade.getBalances(['USDT']),
    (err) => {
      assert.equal(err.message, '未登录')
      assert.equal(err.status, 401)
      return true
    }
  )
  assert.equal(calls.length, 0)
})

test('受保护请求会携带 Bearer 令牌', async () => {
  calls.length = 0
  seedSession()
  nextResponse = { status: 200, body: { user_id: 'u-1', orders: [] } }

  await trade.listOrders({ limit: 5 })
  assert.equal(calls[0].options.headers.Authorization, 'Bearer live-token')
})

// ---------------------------------------------------------------------------
// 非 JSON 响应：Gin 未注册路由返回 text/plain 404、代理返回 HTML 等，
// 必须给出「明确状态说明」，而不是笼统的「非法 JSON」。
// ---------------------------------------------------------------------------

test('接口不存在（text/plain 404）时保留状态码并给出明确说明', async () => {
  calls.length = 0
  seedSession()
  nextResponse = { status: 404, raw: '404 page not found', contentType: 'text/plain' }

  await assert.rejects(
    () => trade.request('/api/v1/me/withdrawals', { method: 'POST', body: { asset: 'ETH', amount: '0.01' } }),
    (err) => {
      assert.equal(err.status, 404)
      assert.equal(err.code, 'invalid_json')
      assert.match(err.message, /404/)
      assert.match(err.message, /接口不存在/)
      assert.doesNotMatch(err.message, /非法 JSON/)
      return true
    }
  )
})

test('503 JSON 错误保留后端原始原因', async () => {
  seedSession()
  nextResponse = { status: 503, body: { error: '提款功能未启用：缺少有效的 SEPOLIA_PRIVATE_KEY' } }

  await assert.rejects(
    () => trade.request('/api/v1/me/withdrawals', { method: 'POST', body: {} }),
    (err) => {
      assert.equal(err.status, 503)
      assert.equal(err.message, '提款功能未启用：缺少有效的 SEPOLIA_PRIVATE_KEY')
      assert.equal(err.code, 'http_503')
      return true
    }
  )
})

test('401 JSON 错误保留后端原因且不误报为非法 JSON', async () => {
  seedSession()
  nextResponse = { status: 401, body: { error: '未认证' } }

  await assert.rejects(
    () => trade.request('/api/v1/me/withdrawals', { method: 'POST', body: {} }),
    (err) => {
      assert.equal(err.status, 401)
      assert.equal(err.message, '登录已过期，请重新登录')
      return true
    }
  )
})

test('代理返回 HTML 时提示 HTML 而非非法 JSON', async () => {
  seedSession()
  nextResponse = { status: 200, raw: '<!doctype html><html><body>vite</body></html>', contentType: 'text/html' }

  await assert.rejects(
    () => trade.request('/api/v1/me/withdrawals'),
    (err) => {
      assert.match(err.message, /HTML/)
      assert.equal(err.code, 'invalid_json')
      return true
    }
  )
})

test('2xx 空响应返回 null 而不是抛错', async () => {
  seedSession()
  nextResponse = { status: 204, raw: '' }

  const result = await trade.request('/api/v1/me/withdrawals', { method: 'POST', body: {} })
  assert.equal(result, null)
})

test('2xx 但 JSON 非法时仍报协议错误', async () => {
  seedSession()
  nextResponse = { status: 200, raw: '{not-json', contentType: 'application/json' }

  await assert.rejects(
    () => trade.request('/api/v1/me/withdrawals'),
    (err) => {
      assert.equal(err.code, 'invalid_json')
      assert.match(err.message, /非 JSON/)
      return true
    }
  )
})
