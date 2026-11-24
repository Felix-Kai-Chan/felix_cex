import { useCallback, useEffect, useRef, useState } from 'react'
import { createChart, CrosshairMode } from 'lightweight-charts'
import { getKlines } from '../api/market.js'
import { marketWS } from '../marketws/client.js'
import { toChartNumber } from '../utils/format.js'

const SYMBOL = 'BTCUSDT'

// 周期定义：key 使用后端契约的小写形式，label 仅用于展示。
const INTERVALS = [
  { key: '1m', label: '1m' },
  { key: '5m', label: '5m' },
  { key: '15m', label: '15m' },
  { key: '1h', label: '1H' },
  { key: '4h', label: '4H' },
  { key: '1d', label: '1D' },
]

const DEFAULT_INTERVAL = '1d'
const HISTORY_LIMIT = 500

// 后端 Kline（decimal string + RFC3339 时间）→ Lightweight Charts 数据点。
// 仅此处将价格字符串转成 Number，且结果只用于图表渲染，不参与业务计算。
function toBar(kline) {
  if (!kline) {
    return null
  }
  const timeMs = new Date(kline.open_time).getTime()
  if (!Number.isFinite(timeMs)) {
    return null
  }
  const time = Math.floor(timeMs / 1000)
  const open = toChartNumber(kline.open)
  const high = toChartNumber(kline.high)
  const low = toChartNumber(kline.low)
  const close = toChartNumber(kline.close)
  if (open === null || high === null || low === null || close === null) {
    return null
  }
  return { time, open, high, low, close }
}

export default function KLineChart() {
  const containerRef = useRef(null)
  const chartRef = useRef(null)
  const seriesRef = useRef(null)
  // 当前图表最后一根 K 线的时间（Unix 秒），用于防止旧数据回退和重复追加。
  const lastTimeRef = useRef(null)
  // 加载期间到达的最新实时 WS K 线；REST 历史返回后据此避免覆盖更新的实时数据。
  const wsLastBarRef = useRef(null)

  const [interval, setInterval] = useState(DEFAULT_INTERVAL)
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')

  // 初始化图表（仅一次）。
  useEffect(() => {
    const el = containerRef.current
    if (!el) {
      return undefined
    }

    const chart = createChart(el, {
      layout: {
        background: { color: '#131a26' },
        textColor: '#8b9bb4',
        fontSize: 11,
      },
      grid: {
        vertLines: { color: 'rgba(35, 47, 66, 0.6)' },
        horzLines: { color: 'rgba(35, 47, 66, 0.6)' },
      },
      crosshair: { mode: CrosshairMode.Normal },
      rightPriceScale: {
        borderColor: '#232f42',
        scaleMargins: { top: 0.12, bottom: 0.12 },
      },
      timeScale: {
        borderColor: '#232f42',
        timeVisible: true,
        secondsVisible: false,
      },
      handleScale: { axisPressedMouseMove: true },
      localization: {
        priceFormatter: (p) => p.toFixed(1),
      },
    })

    const series = chart.addCandlestickSeries({
      upColor: '#2ecc71',
      downColor: '#ff5c5c',
      borderUpColor: '#2ecc71',
      borderDownColor: '#ff5c5c',
      wickUpColor: '#2ecc71',
      wickDownColor: '#ff5c5c',
      priceLineVisible: true,
      priceLineColor: '#4da3ff',
      lastValueVisible: true,
    })

    chartRef.current = chart
    seriesRef.current = series

    const observer = new ResizeObserver((entries) => {
      const entry = entries[0]
      if (!entry) return
      const { width, height } = entry.contentRect
      chart.applyOptions({ width: Math.floor(width), height: Math.floor(height) })
    })
    observer.observe(el)

    return () => {
      observer.disconnect()
      chart.remove()
      chartRef.current = null
      seriesRef.current = null
    }
  }, [])

  // 周期变化：拉取对应历史 K 线，并取消上一次未完成的请求。
  useEffect(() => {
    const series = seriesRef.current
    if (!series) {
      return undefined
    }

    const controller = new AbortController()
    let cancelled = false

    // 切换周期时先清空末根时间，避免与旧周期的实时消息混用比较基准。
    lastTimeRef.current = null
    wsLastBarRef.current = null
    setLoading(true)
    setError('')

    async function load() {
      try {
        const klines = await getKlines(SYMBOL, interval, HISTORY_LIMIT, { signal: controller.signal })
        if (cancelled) {
          return
        }
        const bars = []
        for (const kline of klines) {
          const bar = toBar(kline)
          if (bar) {
            bars.push(bar)
          }
        }
        // 去重（同一时间只保留一条）并保证时间升序。
        bars.sort((a, b) => a.time - b.time)
        const unique = []
        for (const bar of bars) {
          const last = unique[unique.length - 1]
          if (last && last.time === bar.time) {
            unique[unique.length - 1] = bar
          } else {
            unique.push(bar)
          }
        }

        series.setData(unique)
        if (chartRef.current) {
          chartRef.current.timeScale().fitContent()
        }

        // 若历史请求期间已收到更新的实时 K 线，不能被较旧的 REST 历史覆盖。
        const liveBar = wsLastBarRef.current
        const restLast = unique.length > 0 ? unique[unique.length - 1].time : null
        if (liveBar && (restLast === null || liveBar.time >= restLast)) {
          series.update(liveBar)
          lastTimeRef.current = liveBar.time
        } else {
          lastTimeRef.current = restLast
        }
        setLoading(false)
      } catch (err) {
        if (err && err.name === 'AbortError') {
          return
        }
        if (!cancelled) {
          setError(err && err.message ? err.message : 'K 线加载失败')
          setLoading(false)
        }
      }
    }

    load()

    return () => {
      cancelled = true
      controller.abort()
    }
  }, [interval])

  // 实时 K 线：订阅当前周期的 kline 频道，切换周期时自动取消旧订阅。
  useEffect(() => {
    const channel = `kline_${interval}@${SYMBOL}`

    const onKline = (message) => {
      if (message.type !== 'kline') {
        return
      }
      const series = seriesRef.current
      if (!series) {
        return
      }
      const bar = toBar(message.data)
      if (!bar) {
        return
      }
      const last = lastTimeRef.current
      // 旧数据（时间早于当前末根）直接忽略，避免旧值覆盖新值。
      if (last !== null && bar.time < last) {
        return
      }
      // 同一时间：update 覆盖末根；更新的时间：update 追加新根。
      // 两种情况都不会产生重复根，也满足「同一时间不重复追加」。
      series.update(bar)
      lastTimeRef.current = bar.time
      wsLastBarRef.current = bar
    }

    marketWS.subscribe(channel, onKline)
    marketWS.connect().catch(() => {
      /* 重连由管理器负责 */
    })

    return () => {
      marketWS.unsubscribe(channel, onKline)
    }
  }, [interval])

  const handleInterval = useCallback((next) => {
    setInterval((prev) => (prev === next ? prev : next))
  }, [])

  const currentLabel = (INTERVALS.find((item) => item.key === interval) || INTERVALS[0]).label

  let statusText = '实时行情'
  if (loading) statusText = '历史加载中…'
  else if (error) statusText = `加载失败：${error}`

  return (
    <div className="chart-wrap">
      <div className="chart-toolbar">
        <span>{`BTC/USDT · ${currentLabel}`}</span>
        <div className="intervals">
          {INTERVALS.map((item) => (
            <button
              key={item.key}
              className={`interval${item.key === interval ? ' active' : ''}`}
              type="button"
              onClick={() => handleInterval(item.key)}
            >
              {item.label}
            </button>
          ))}
        </div>
        <span style={{ marginLeft: 'auto' }}>{statusText}</span>
      </div>
      <div className="chart-canvas" ref={containerRef} />
    </div>
  )
}
