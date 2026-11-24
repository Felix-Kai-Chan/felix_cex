// Market Data Service 实时行情 WebSocket 管理器（单例）。
//
// 设计目标：
//   1. 全前端共享「唯一」一条 WebSocket 连接，避免每个组件各自创建连接。
//   2. 以「频道 key」为单位做引用计数：多个组件订阅同一频道时共用同一条数据流，
//      任一组件卸载只移除自己的回调，不会误取消其他组件仍在使用的订阅。
//   3. 断线采用指数退避自动重连，重连成功后自动恢复仍然有效（仍有回调）的订阅。
//   4. 严格遵循后端 marketws 协议，不自定义订阅格式。
//
// 后端协议（internal/marketws）：
//   - 连接：ws://<host>/ws/market
//   - 订阅：{"method":"SUBSCRIBE","params":["ticker@BTCUSDT","kline_1m@BTCUSDT", ...],"id":1}
//   - 取消：{"method":"UNSUBSCRIBE","params":[...],"id":...}
//   - 应答：{"id":..., "result":{"channels":[...]}} 或 {"id":..., "error":{"code","message"}}
//   - 推送：{"type":"ticker"|"bookTicker"|"kline"|"market_status","symbol","interval"?,"data","timestamp"}
//   - 订阅成功后服务端会立即下发一条当前快照（当前 ticker / 最新一根 K 线 / 当前状态）。
//
// 频道 key 规则（与后端 channel.key() 一致）：
//   ticker@BTCUSDT / bookTicker@BTCUSDT / kline_<interval>@BTCUSDT / status@BTCUSDT
//   depth@BTCUSDT / aggTrade@BTCUSDT

const DEFAULT_WS_URL = '/ws/market'

// 指数退避参数：1s 起，逐次翻倍，上限 30s。
const INITIAL_RETRY_DELAY_MS = 1000
const MAX_RETRY_DELAY_MS = 30000

function resolveWsUrl() {
  const envUrl = import.meta.env?.VITE_MARKET_WS_URL
  if (envUrl && envUrl.trim() !== '') {
    return envUrl
  }
  return DEFAULT_WS_URL
}

// 将后端推送消息转换为对应的频道 key；无法识别时返回 null。
function channelKeyOf(message) {
  const { type, symbol, interval } = message
  if (!type || !symbol) {
    return null
  }
  switch (type) {
    case 'ticker':
      return `ticker@${symbol}`
    case 'bookTicker':
      return `bookTicker@${symbol}`
    case 'kline':
      return interval ? `kline_${interval}@${symbol}` : null
    case 'market_status':
      return `status@${symbol}`
    case 'depth':
      // 外部市场部分深度快照。
      return `depth@${symbol}`
    case 'agg_trade':
      // 外部市场聚合成交；频道 key 与后端 channel.key() 一致为大驼峰 aggTrade。
      return `aggTrade@${symbol}`
    default:
      return null
  }
}

export class MarketWS {
  constructor({ url } = {}) {
    this.url = url || resolveWsUrl()

    /** @type {WebSocket|null} */
    this.ws = null
    /** @type {Map<string, Set<(msg: any) => void>>} channelKey -> 回调集合 */
    this.subs = new Map()
    /** @type {Set<string>} 已登记到服务端的频道 key，重连时据此恢复订阅 */
    this.subscribedKeys = new Set()
    /** @type {Promise<void>|null} 进行中的连接 Promise，避免重复建立连接 */
    this.connecting = null
    /** @type {boolean} 是否为「主动关闭」，用于区分断线重连与正常关闭 */
    this.closeRequested = false
    /** @type {ReturnType<typeof setTimeout>|null} */
    this.retryTimer = null
    this.retryDelay = INITIAL_RETRY_DELAY_MS
    /** @type {string} 连接生命周期状态：closed | connecting | open */
    this.state = 'closed'
  }

  /** 是否已处于可发送状态。 */
  get isOpen() {
    return this.ws !== null && this.ws.readyState === WebSocket.OPEN
  }

  /** 建立连接（幂等）。返回的 Promise 在连接打开后 resolve。 */
  connect() {
    if (this.isOpen) {
      return Promise.resolve()
    }
    if (this.connecting) {
      return this.connecting
    }

    this.closeRequested = false
    this.state = 'connecting'

    this.connecting = new Promise((resolve, reject) => {
      let ws
      try {
        ws = new WebSocket(this.url)
      } catch (err) {
        this.state = 'closed'
        this.connecting = null
        reject(err)
        return
      }

      this.ws = ws

      ws.onopen = () => {
        this.state = 'open'
        this.retryDelay = INITIAL_RETRY_DELAY_MS
        // 断线重连后恢复所有仍然有效的订阅（服务端会为每个频道补发快照）。
        if (this.subscribedKeys.size > 0) {
          this.sendRaw({
            method: 'SUBSCRIBE',
            params: Array.from(this.subscribedKeys),
            id: Date.now(),
          })
        }
        this.connecting = null
        resolve()
      }

      ws.onmessage = (event) => {
        this.handleMessage(event.data)
      }

      ws.onerror = () => {
        // 具体的失败处理交给 onclose：浏览器在 error 之后通常触发 close。
        // 若连接尚未建立就出错，则主动关闭以触发重连流程。
        if (this.connecting) {
          try {
            ws.close()
          } catch {
            /* ignore */
          }
        }
      }

      ws.onclose = () => {
        const wasConnecting = this.connecting !== null
        this.ws = null
        this.state = 'closed'
        if (wasConnecting) {
          this.connecting = null
          reject(new Error('WebSocket 连接失败'))
        }
        if (!this.closeRequested) {
          this.scheduleReconnect()
        }
      }
    })

    return this.connecting
  }

  /**
   * 订阅一个频道。
   * @param {string} channelKey 频道 key，例如 'ticker@BTCUSDT'
   * @param {(msg: any) => void} callback 收到该频道消息时的回调
   * @returns {() => void} 取消订阅函数（务必在组件卸载时调用）
   */
  subscribe(channelKey, callback) {
    let callbacks = this.subs.get(channelKey)
    const isNewChannel = !callbacks
    if (!callbacks) {
      callbacks = new Set()
      this.subs.set(channelKey, callbacks)
    }
    callbacks.add(callback)

    if (isNewChannel) {
      this.subscribedKeys.add(channelKey)
      if (this.isOpen) {
        // 已连接：立即登记该频道；服务端会随后补发一条快照。
        this.sendRaw({
          method: 'SUBSCRIBE',
          params: [channelKey],
          id: Date.now(),
        })
      } else {
        // 未连接：确保建立连接，onopen 时会统一恢复所有 subscribedKeys。
        this.connect().catch(() => {
          /* 失败由 onclose 的重连逻辑处理 */
        })
      }
    }

    return () => this.unsubscribe(channelKey, callback)
  }

  /**
   * 取消订阅（引用计数递减）。仅当该频道没有任何回调时才真正取消并释放连接。
   * @param {string} channelKey
   * @param {(msg: any) => void} callback
   */
  unsubscribe(channelKey, callback) {
    const callbacks = this.subs.get(channelKey)
    if (!callbacks) {
      return
    }
    callbacks.delete(callback)
    if (callbacks.size > 0) {
      return
    }

    // 该频道已无订阅者
    this.subs.delete(channelKey)
    this.subscribedKeys.delete(channelKey)

    if (this.subs.size === 0) {
      // 全应用已无任何订阅：主动关闭连接，释放服务端名额。
      this.close()
      return
    }

    if (this.isOpen) {
      this.sendRaw({
        method: 'UNSUBSCRIBE',
        params: [channelKey],
        id: Date.now(),
      })
    }
    // 未连接时无需发送：下次 onopen 只恢复剩余 subscribedKeys 即可。
  }

  /** 主动关闭连接并清空所有订阅（用于整体清理）。 */
  close() {
    this.closeRequested = true
    if (this.retryTimer) {
      clearTimeout(this.retryTimer)
      this.retryTimer = null
    }
    if (this.ws) {
      try {
        this.ws.close()
      } catch {
        /* ignore */
      }
    }
    this.ws = null
    this.connecting = null
    this.state = 'closed'
    this.subs.clear()
    this.subscribedKeys.clear()
  }

  sendRaw(payload) {
    if (!this.isOpen) {
      return
    }
    try {
      this.ws.send(JSON.stringify(payload))
    } catch {
      /* 发送失败交由 onclose 处理 */
    }
  }

  handleMessage(raw) {
    let message
    try {
      message = JSON.parse(raw)
    } catch {
      // 非 JSON（或非法 JSON）：忽略，不影响连接。
      return
    }
    if (!message || typeof message !== 'object') {
      return
    }

    // 订阅应答 / 错误应答（带 id/result/error），不对前端组件分发。
    if (message.result !== undefined || message.error !== undefined) {
      return
    }

    const key = channelKeyOf(message)
    if (!key) {
      return
    }
    const callbacks = this.subs.get(key)
    if (!callbacks || callbacks.size === 0) {
      return
    }

    // 回调异常必须隔离，避免一个组件的错误影响其他订阅者。
    for (const callback of callbacks) {
      try {
        callback(message)
      } catch {
        /* ignore callback errors */
      }
    }
  }

  scheduleReconnect() {
    if (this.closeRequested || this.retryTimer) {
      return
    }
    const delay = this.retryDelay
    this.retryTimer = setTimeout(() => {
      this.retryTimer = null
      this.retryDelay = Math.min(this.retryDelay * 2, MAX_RETRY_DELAY_MS)
      if (this.subs.size > 0) {
        this.connect().catch(() => {
          /* 下一轮 onclose 会继续退避重连 */
        })
      }
    }, delay)
  }
}

// 全应用唯一实例。
export const marketWS = new MarketWS()

export default marketWS
