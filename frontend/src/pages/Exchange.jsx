import { useCallback, useEffect, useState } from 'react'
import MarketHeader from '../components/MarketHeader.jsx'
import OrderBook from '../components/OrderBook.jsx'
import RecentTrades from '../components/RecentTrades.jsx'
import KLineChart from '../components/KLineChart.jsx'
import OrderPanel from '../components/OrderPanel.jsx'
import BalanceStrip from '../components/BalanceStrip.jsx'
import OrdersTabs from '../components/OrdersTabs.jsx'
import { tradeWS } from '../tradews/client.js'

export default function Exchange() {
  // refreshKey 是「交易数据刷新信号」：下单成功、撤单成功、收到私有订单事件时自增，
  // 余额与订单组件据此重新拉取真实数据。
  const [refreshKey, setRefreshKey] = useState(0)
  const requestRefresh = useCallback(() => {
    setRefreshKey((current) => current + 1)
  }, [])

  // 私有 WebSocket：只用于后端已支持的私有事件（撤单成功、GTD 到期）触发刷新。
  // 成交与订单列表仍由 OrdersTabs 的 REST 轮询保证更新。
  // 组件卸载（退出登录/离开交易页）时取消订阅，连接随之关闭。
  useEffect(() => {
    const unsubscribe = tradeWS.subscribe(() => {
      requestRefresh()
    })
    return unsubscribe
  }, [requestRefresh])

  return (
    <div className="exchange">
      <MarketHeader />

      <div className="exchange-grid">
        <div className="col">
          <OrderBook />
          <RecentTrades />
        </div>

        <div className="col">
          <div className="panel" style={{ flex: 1, minHeight: 0 }}>
            <KLineChart />
          </div>
          <BalanceStrip refreshKey={refreshKey} />
          <OrdersTabs refreshKey={refreshKey} onTradeChanged={requestRefresh} />
        </div>

        <div className="col">
          <OrderPanel refreshKey={refreshKey} onTradeChanged={requestRefresh} />
        </div>
      </div>
    </div>
  )
}
