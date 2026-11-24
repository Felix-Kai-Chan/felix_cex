import test from 'node:test'
import assert from 'node:assert/strict'
import * as session from './session.js'

// 最小浏览器 localStorage / window 模板。
function makeWindow(store) {
  return {
    localStorage: {
      getItem: (key) => (store.has(key) ? store.get(key) : null),
      setItem: (key, value) => store.set(key, String(value)),
      removeItem: (key) => store.delete(key),
    },
    dispatchEvent: () => {},
  }
}

const store = new Map()
globalThis.window = makeWindow(store)

// Node 未必在全局暴露 Event，统一垫一下（只影响测试环境）。
if (typeof globalThis.Event === 'undefined') {
  globalThis.Event = class Event {
    constructor(type) {
      this.type = type
    }
  }
}

test('saveSession 正常写入后 loadSession 能恢复', () => {
  store.clear()
  session.saveSession({ token: 't-abc', userId: 'u-1', expiresAt: '2099-01-01T00:00:00Z' })
  const loaded = session.loadSession()
  assert.equal(loaded.token, 't-abc')
  assert.equal(loaded.userId, 'u-1')
  assert.equal(loaded.expiresAt, '2099-01-01T00:00:00Z')
})

test('loadSession 缺少 token 时返回 null 并清理会话', () => {
  store.clear()
  store.set('felix.auth.user_id', 'u-1')
  const loaded = session.loadSession()
  assert.equal(loaded, null)
  assert.equal(store.size, 0)
})

test('loadSession 缺少 userId 时返回 null 并清理会话', () => {
  store.clear()
  store.set('felix.auth.token', 't-abc')
  const loaded = session.loadSession()
  assert.equal(loaded, null)
  assert.equal(store.size, 0)
})

test('loadSession 过期会话返回 null 并清理会话', () => {
  store.clear()
  store.set('felix.auth.token', 't-abc')
  store.set('felix.auth.user_id', 'u-1')
  store.set('felix.auth.expires_at', '2000-01-01T00:00:00Z')
  const loaded = session.loadSession()
  assert.equal(loaded, null)
  assert.equal(store.size, 0)
})

test('saveSession 缺少 token/userId 抛出 invalid_session', () => {
  store.clear()
  assert.throws(
    () => session.saveSession({ token: '', userId: 'u-1' }),
    (err) => err instanceof session.SessionStorageError && err.code === 'invalid_session'
  )
  assert.equal(store.size, 0)
})

test('localStorage 不可用时抛出 storage_unavailable', () => {
  store.clear()
  const originalWindow = globalThis.window
  globalThis.window = undefined
  try {
    assert.throws(
      () => session.saveSession({ token: 't-abc', userId: 'u-1' }),
      (err) => err instanceof session.SessionStorageError && err.code === 'storage_unavailable'
    )
    assert.equal(store.size, 0)
  } finally {
    globalThis.window = originalWindow
  }
})

test('localStorage 写入失败时抛出 storage_write_failed 且清理已写入的半截会话', () => {
  store.clear()
  // 第一次写入（token）成功，第二次写入（user_id）失败：模拟部分成功。
  let writes = 0
  const partialStore = {
    getItem: (key) => (store.has(key) ? store.get(key) : null),
    setItem: (key, value) => {
      writes += 1
      if (writes > 1) {
        throw new Error('QuotaExceededError')
      }
      store.set(key, String(value))
    },
    removeItem: (key) => store.delete(key),
  }
  const originalWindow = globalThis.window
  globalThis.window = { localStorage: partialStore, dispatchEvent: () => {} }
  try {
    assert.throws(
      () => session.saveSession({ token: 't-abc', userId: 'u-1' }),
      (err) => err instanceof session.SessionStorageError && err.code === 'storage_write_failed'
    )
    // 半截会话必须被清理，避免残留「有 token 没 user_id」的脏状态。
    assert.equal(store.size, 0)
  } finally {
    globalThis.window = originalWindow
  }
})

test('saveSession 回读不一致时抛出 storage_verification_failed 并清理', () => {
  store.clear()
  // 模拟写入后读回来为空（例如分区存储被限制）：
  const leakyStore = {
    getItem: () => null,
    setItem: () => {},
    removeItem: () => {},
  }
  const originalWindow = globalThis.window
  globalThis.window = { localStorage: leakyStore, dispatchEvent: () => {} }
  try {
    assert.throws(
      () => session.saveSession({ token: 't-abc', userId: 'u-1' }),
      (err) => err.code === 'storage_verification_failed'
    )
    assert.equal(store.size, 0)
  } finally {
    globalThis.window = originalWindow
  }
})

test('notifyUnauthorized 派发 felix:unauthorized 事件', () => {
  store.clear()
  let received = null
  globalThis.window.dispatchEvent = (event) => {
    received = event
  }
  session.notifyUnauthorized()
  assert.equal(received.type, session.UNAUTHORIZED_EVENT)
})

test('clearSession 清理全部三个 key', () => {
  store.clear()
  store.set('felix.auth.token', 't')
  store.set('felix.auth.user_id', 'u')
  store.set('felix.auth.expires_at', '2099-01-01T00:00:00Z')
  session.clearSession()
  assert.equal(store.size, 0)
})
