// 仅保留 Bot Center 的展示数据。
//
// 交易、余额、订单、成交、K 线、盘口等数据已全部切换到真实后端接口：
//   - 行情：src/api/market.js + src/marketws/（Market Data Service）
//   - 资金/订单/成交：src/api/trade.js（FELIX 交易后端）
// 原先的 market / ticker / accounts / orderBook / recentTrades / candles /
// openOrders / orderHistory / tradeHistory / ledgerRows 均已删除，
// 避免出现「界面显示 Mock 值但看起来像真实数据」的误导。
//
// Bot Center 本阶段不接入真实 Bot，因此这里仍为静态展示数据。

export const bots = [
  {
    id: 'maker',
    name: 'Maker Bot',
    role: 'BTC/USDT 双边挂单',
    status: 'running',
    metrics: [
      { label: '挂单数量', value: '8' },
      { label: '今日成交', value: '1,284' },
      { label: '库存 BTC', value: '0.3421' },
      { label: '库存 USDT', value: '23,410.20' },
      { label: '运行时长', value: '6h 12m' },
      { label: '上次心跳', value: '3s 前' },
    ],
  },
  {
    id: 'taker-a',
    name: 'Taker Bot A',
    role: '主动买方向策略',
    status: 'running',
    metrics: [
      { label: '累计订单', value: '412' },
      { label: '成交率', value: '78.4%' },
      { label: '持仓 BTC', value: '0.1204' },
      { label: '盈亏 USDT', value: '+1,204.55' },
      { label: '运行时长', value: '4h 03m' },
      { label: '上次心跳', value: '2s 前' },
    ],
  },
  {
    id: 'taker-b',
    name: 'Taker Bot B',
    role: '主动卖方向策略',
    status: 'stopped',
    metrics: [
      { label: '累计订单', value: '0' },
      { label: '成交率', value: '-' },
      { label: '持仓 BTC', value: '0.0000' },
      { label: '盈亏 USDT', value: '+0.00' },
      { label: '运行时长', value: '-' },
      { label: '上次心跳', value: '—' },
    ],
  },
]
