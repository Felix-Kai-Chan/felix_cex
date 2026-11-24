// Market Data Service 的 JSON 契约类型定义（仅 JSDoc，不引入 TypeScript）。
//
// 所有字段名与 Go 后端 internal/marketdata/types.go 的 json tag 一一对应。
//
// 精度约定：
//   - 价格 / 数量 / 成交额（last_price、open、volume、quote_volume ...）均为
//     decimal string，前端不得在业务层转成 Number。
//   - 时间字段为 Go time.Time 默认序列化结果：RFC3339 字符串（例如
//     "2026-01-15T10:30:00Z"）。零值时间为 "0001-01-01T00:00:00Z"。
//   - 布尔字段（is_closed、connected）为 boolean。

/**
 * 某一交易对的最新行情快照（REST /ticker、/tickers 元素；WebSocket ticker/bookTicker 的 data）。
 * 注意：这是 24h 统计与最优买卖价的合并结果，不是完整盘口。
 *
 * @typedef {object} Ticker
 * @property {string} symbol                 交易对，例如 "BTCUSDT"
 * @property {string} last_price             最新价（decimal string）
 * @property {string} bid_price              买一价（decimal string）
 * @property {string} ask_price              卖一价（decimal string）
 * @property {string} high_24h               24h 最高价（decimal string）
 * @property {string} low_24h                24h 最低价（decimal string）
 * @property {string} volume_24h             24h 成交量（decimal string）
 * @property {string} quote_volume_24h       24h 成交额（decimal string）
 * @property {string} change_percent_24h     24h 涨跌幅百分比（decimal string）
 * @property {string} event_time             事件时间（RFC3339 字符串）
 * @property {string} updated_at             更新时间（RFC3339 字符串）
 */

/**
 * 最优买卖价（REST /bookTicker）。
 * 仅含最优买价/卖价，并非完整盘口深度。
 *
 * @typedef {object} BookTicker
 * @property {string} symbol                 交易对
 * @property {string} bid_price              买一价（decimal string）
 * @property {string} ask_price              卖一价（decimal string）
 * @property {string} event_time             事件时间（RFC3339 字符串）
 * @property {string} updated_at             更新时间（RFC3339 字符串）
 */

/**
 * 一根 K 线（REST /klines 元素；WebSocket kline 的 data）。
 *
 * @typedef {object} Kline
 * @property {string} symbol                 交易对
 * @property {string} interval               K 线周期，例如 "1m" | "5m" | "15m" | "1h" | "4h" | "1d"
 * @property {string} open_time              开盘时间（RFC3339 字符串）
 * @property {string} close_time             收盘时间（RFC3339 字符串）
 * @property {string} open                   开盘价（decimal string）
 * @property {string} high                   最高价（decimal string）
 * @property {string} low                    最低价（decimal string）
 * @property {string} close                  收盘价（decimal string）
 * @property {string} volume                 成交量（decimal string）
 * @property {string} quote_volume           成交额（decimal string）
 * @property {number} trade_count            成交笔数
 * @property {boolean} is_closed             该周期是否已收盘
 */

/**
 * 盘口一档（外部市场 partial depth）。
 *
 * @typedef {object} DepthLevel
 * @property {string} price     价格（decimal string）
 * @property {string} quantity  数量（decimal string）
 */

/**
 * Binance 外部市场部分深度快照（REST /depth；WebSocket depth 的 data）。
 *
 * 约定：
 *   - bids 价格降序、asks 价格升序（以服务端排序为准）；
 *   - last_update_id 为 Binance lastUpdateId，用于拒绝旧快照覆盖新快照；
 *   - partial depth 无事件时间，只有本地接收时间 updated_at（RFC3339）。
 *
 * @typedef {object} Depth
 * @property {string} symbol                       交易对
 * @property {DepthLevel[]} bids                   买盘（价格降序）
 * @property {DepthLevel[]} asks                   卖盘（价格升序）
 * @property {number} last_update_id               Binance lastUpdateId
 * @property {string} updated_at                   本地接收时间（RFC3339 字符串）
 */

/**
 * Binance 外部市场聚合成交（REST /aggTrades 元素；WebSocket agg_trade 的 data）。
 * 注意：这是外部市场成交，不是 FELIX 内部撮合成交。
 *
 * @typedef {object} AggTrade
 * @property {string} symbol                   交易对
 * @property {number} id                       Binance aggTradeId
 * @property {string} price                    成交价（decimal string）
 * @property {string} quantity                 成交数量（decimal string）
 * @property {'buy'|'sell'} side               主动成交方（buy=主动买，sell=主动卖）
 * @property {boolean} is_buyer_maker          Binance 原始 m 字段
 * @property {string} trade_time               成交时间（RFC3339 字符串）
 * @property {string} event_time               事件时间（RFC3339 字符串）
 */

/**
 * 行情连接状态（REST /status、/statuses 元素）。
 *
 * @typedef {object} MarketStatus
 * @property {string} symbol                 交易对
 * @property {boolean} connected             是否已连接上游行情源
 * @property {string} last_message_at        最近一次收到消息的时间（RFC3339 字符串）
 * @property {string} last_error             最近一次错误信息（无错误时为空字符串）
 * @property {number} reconnect_count        重连次数
 * @property {string} updated_at             更新时间（RFC3339 字符串）
 */

/**
 * WebSocket 推送消息信封（/ws/market 下发）。
 * type 取值见下方 MarketWsMessageType。
 *
 * 载荷差异（注意）：
 *   - ticker / bookTicker / kline / market_status：data 为单个对象；
 *   - depth：data 为完整盘口对象（每次推送都是完整快照）；
 *   - agg_trade：订阅快照的 data 为「成交数组」，实时推送的 data 为「单条成交对象」。
 *
 * @typedef {object} MarketWsMessage
 * @property {'ticker'|'bookTicker'|'kline'|'market_status'|'depth'|'agg_trade'} type 消息类型
 * @property {string} symbol                 交易对
 * @property {string} [interval]             K 线周期（仅 kline 消息存在）
 * @property {Ticker|Kline|MarketStatus|Depth|AggTrade|AggTrade[]} data 消息载荷
 * @property {string} timestamp              服务端推送时间（RFC3339 字符串）
 */

/**
 * WebSocket 消息类型常量值（与后端 marketws 协议一致）。
 * 注意 bookTicker 的类型字符串为 "bookTicker"，外部深度为 "depth"，聚合成交为 "agg_trade"。
 *
 * @typedef {'ticker'|'bookTicker'|'kline'|'market_status'|'depth'|'agg_trade'} MarketWsMessageType
 */

/**
 * 订阅/取消订阅请求（客户端发往 /ws/market）。
 *
 * @typedef {object} MarketSubscriptionRequest
 * @property {'SUBSCRIBE'|'UNSUBSCRIBE'} method 请求方法
 * @property {string[]} params 频道列表，例如 ["ticker@BTCUSDT","kline_1m@BTCUSDT"]
 * @property {number|string} [id] 客户端请求 id，服务端应答会原样返回
 */

/**
 * 订阅/取消订阅应答。
 *
 * @typedef {object} MarketSubscriptionResponse
 * @property {number|string} [id] 对应请求 id
 * @property {{ channels: string[] }} [result] 成功时的已订阅频道
 * @property {{ code: string, message: string }} [error] 失败时的错误信息
 */

/**
 * GET /api/v1/market/symbols 的响应。
 *
 * @typedef {object} SymbolsResponse
 * @property {string[]} symbols   受支持的交易对
 * @property {string[]} intervals 受支持的 K 线周期
 */

/**
 * GET /health 的响应。
 *
 * @typedef {object} HealthResponse
 * @property {string} status 固定为 "alive"
 */

/**
 * GET /ready 的响应（就绪时）。
 *
 * @typedef {object} ReadyResponse
 * @property {string} status   固定为 "ready"
 * @property {string[]} symbols 已有可用行情数据的交易对
 */

// 本文件仅承载 JSDoc 类型，无运行时代码；导出空对象以保持模块语义清晰。
export {}
