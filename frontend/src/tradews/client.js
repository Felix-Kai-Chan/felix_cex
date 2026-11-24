// 交易用户私有 WebSocket 客户端（FELIX 交易后端 GET /ws?token=<token>）。
//
// 与 marketws/client.js（行情服务 /ws/market）完全独立：
//   - 这里只承载「当前登录用户的私有订单事件」；
//   - 行情服务是公共数据通道，绝不能当作用户私有订单通道使用。
//
// 后端协议（internal/api/handler/tradews.go + internal/websocket/message.go）：
//   - 连接：ws://<host>/ws?token=<hmac_token>，令牌在 Upgrade 之前校验；
//   - 消息：{"type":"order"|"trade","data":{...},"timestamp":<ms>}，不含 OwnerID；
//   - 私有事件目前只有两类：
//       type="order", data={"order_id","status"}  → 撤单成功、GTD 到期
//       type="trade", data=[{price,quantity}]     → 内部撮合公共成交（非私有）
//   - 后端没有「我的订单成交/部分成交」私有推送，因此成交与订单列表
//     仍然由 REST 轮询保证新鲜度，本客户端只负责「收到私有事件后触发刷新」。
//
// 令牌安全：
//   - 令牌只出现在 WebSocket URL 的查询参数中（浏览器原生 WebSocket 无法设置
//     Authorization 头），本文件绝不打印 URL、令牌或连接串；
//   - 抛出的错误信息只描述原因，不包含令牌。
//
// 已知后端限制：internal/websocket/client.go 的 ReadPump 只在收到 pong 时
// 才刷新 60s 读超时，而服务端从不主动发 ping，因此连接大约每 60 秒会被服务端
// 关闭一次。客户端依赖下面的指数退避重连自动恢复（服务端会在重连后补发最近
// 60 秒的私有事件），不会丢失数据。修复需要后端增加 ping ticker，属于后续批次。

import { getToken } from '../auth/session.js'

const DEFAULT_WS_PATH = '/ws'

// 指数退避参数：1s 起，逐次翻倍，上限 30s。
const INITIAL_RETRY_DELAY_MS = 1000
const MAX_RETRY_DELAY_MS = 30000

function resolveWsUrl() {
  const envUrl = import.meta.env?.VITE_TRADE_WS_URL
  if (envUrl && String(envUrl).trim() !== '') {
    return String(envUrl).trim()
  }
  // 默认同源相对地址：开发环境由 Vite dev proxy 转发到 :8080。
  if (typeof window === 'undefined' || !window.location) {
    return DEFAULT_WS_PATH
  }
  const protocol = window.location.protocol === 'https:' ? 'wss:' : 'ws:'
  return `${protocol}//${window.location.host}${DEFAULT_WS_PATH}`
}

function buildUrlWithToken(url, token) {
  const separator = url.includes('?') ? '&' : '?'
  return `${url}${separator}token=${encodeURIComponent(token)}`
}

export class TradeWS {
  constructor({ url } = {}) {
    this.url = url || resolveWsUrl()

    /** @type {WebSocket|null} */
    this.ws = null
    /** @type {Set<(event: {type: string, data: any}) => void>} */
    this.listeners = new Set()
    /** @type {Promise<void>|null} 进行中的连接 Promise，避免重复建连 */
    this.connecting = null
    /** @type {ReturnType<typeof setTimeout>|null} */
    this.retryTimer = null
    /** @type {boolean} 是否为主动关闭（区分断线重连与正常关闭） */
    this.closeRequested = false
    this.retryDelay = INITIAL_RETRY_DELAY_MS
    /** @type {'closed'|'connecting'|'open'|'unauthorized'} */
    this.state = 'closed'
  }

  get isOpen() {
    return this.ws !== null && this.ws.readyState === WebSocket.OPEN
  }

  /**
   * 订阅私有事件。返回取消订阅函数（务必在组件卸载时调用）。
   * @param {(event: { type: string, data: any }) => void} listener
   * @returns {() => void}
   */
  subscribe(listener) {
    if (typeof listener !== 'function') {
      return () => {}
    }
    this.listeners.add(listener)
    if (!this.isOpen && !this.connecting) {
      this.connect().catch(() => {
        /* 失败由 onclose 的退避重连处理 */
      })
    }
    return () => this.unsubscribe(listener)
  }

  unsubscribe(listener) {
    this.listeners.delete(listener)
    if (this.listeners.size === 0) {
      // 全应用已无订阅者：主动关闭，释放服务端名额。
      this.close()
    }
  }

  /** 建立连接（幂等）。返回的 Promise 在连接打开后 resolve。 */
  connect() {
    if (this.isOpen) {
      return Promise.resolve()
    }
    if (this.connecting) {
      return this.connecting
    }

    const token = getToken()
    if (!token) {
      // 没有会话就不建连，也不重试：等待用户重新登录后由新的订阅触发。
      this.state = 'unauthorized'
      return Promise.reject(new Error('未登录，无法建立私有连接'))
    }

    this.closeRequested = false
    this.state = 'connecting'

    this.connecting = new Promise((resolve, reject) => {
      let socket
      try {
        // 只在建连时使用令牌，绝不写入任何日志或错误对象。
        socket = new WebSocket(buildUrlWithToken(this.url, token))
      } catch {
        this.state = 'closed'
        this.connecting = null
        reject(new Error('私有连接创建失败'))
        return
      }

      this.ws = socket

      socket.onopen = () => {
        // StrictMode（dev 下 effect 双执行）会先卸载再挂载：旧连接可能在新连接之后
        // 才完成握手。这里只认当前 socket，旧连接直接关闭，绝不覆盖新连接的状态。
        if (this.ws !== socket) {
          try {
            socket.close()
          } catch {
            /* ignore */
          }
          return
        }
        this.state = 'open'
        this.retryDelay = INITIAL_RETRY_DELAY_MS
        this.connecting = null
        resolve()
      }

      socket.onmessage = (event) => {
        if (this.ws !== socket) {
          return
        }
        this.handleMessage(event.data)
      }

      socket.onerror = () => {
        // 具体处理交给 onclose：浏览器在 error 之后通常会触发 close。
        if (this.ws === socket && this.connecting) {
          try {
            socket.close()
          } catch {
            /* ignore */
          }
        }
      }

      socket.onclose = () => {
        if (this.ws !== socket) {
          // 旧连接的关闭事件：仅让自己的 Promise 收敛，不触碰当前连接状态。
          reject(new Error('私有连接已关闭'))
          return
        }
        this.ws = null
        this.state = 'closed'
        if (this.connecting) {
          this.connecting = null
          reject(new Error('私有连接建立失败'))
        }
        if (!this.closeRequested) {
          this.scheduleReconnect()
        }
      }
    })

    return this.connecting
  }

  /** 主动关闭并清空订阅。 */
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
    this.listeners.clear()
  }

  handleMessage(raw) {
    let message
    try {
      message = JSON.parse(raw)
    } catch {
      return
    }
    if (!message || typeof message !== 'object') {
      return
    }

    // 只有后端明确标记的私有订单事件才被视为「我的订单变化」。
    // type="trade" 是内部撮合的公共成交行情，不属于用户私有订单通道，直接忽略。
    if (message.type !== 'order') {
      return
    }

    const event = { type: message.type, data: message.data ?? null }
    for (const listener of this.listeners) {
      try {
        listener(event)
      } catch {
        /* 单个订阅者异常不影响其他订阅者 */
      }
    }
  }

  scheduleReconnect() {
    if (this.closeRequested || this.retryTimer) {
      return
    }
    if (this.listeners.size === 0) {
      return
    }
    // 会话已过期时不再重试：REST 请求的 401 会触发退出登录并卸载订阅者。
    if (!getToken()) {
      this.state = 'unauthorized'
      return
    }

    const delay = this.retryDelay
    this.retryTimer = setTimeout(() => {
      this.retryTimer = null
      this.retryDelay = Math.min(this.retryDelay * 2, MAX_RETRY_DELAY_MS)
      if (this.listeners.size > 0) {
        this.connect().catch(() => {
          /* 下一轮 onclose 会继续退避重连 */
        })
      }
    }, delay)
  }
}

// 全应用唯一实例。
export const tradeWS = new TradeWS()

export default tradeWS
