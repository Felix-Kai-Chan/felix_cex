import { useCallback, useEffect, useState } from 'react'
import {
  ROLE_LABEL,
  STATUS_LABEL,
  clearHalt,
  listBots,
  pauseBot,
  resumeBot,
  startBot,
  stopAllBots,
  stopBot,
} from '../api/bot.js'
import BotFundDialog from '../components/BotFundDialog.jsx'
import BotSettingsDialog from '../components/BotSettingsDialog.jsx'
import { describeFundingSuccess, resolveBotFundTarget } from '../utils/botFunding.js'

const POLL_MS = 4000

function formatTime(value) {
  if (!value) {
    return '—'
  }
  const ms = Date.parse(value)
  if (!Number.isFinite(ms)) {
    return '—'
  }
  return new Date(ms).toLocaleTimeString('zh-CN', { hour12: false })
}

function StatusBadge({ status }) {
  return (
    <span className={`bot-status ${status}`}>
      <span className="dot" />
      {STATUS_LABEL[status] || status}
    </span>
  )
}

function BalanceCell({ label, balance }) {
  return (
    <div className="bot-metric">
      <span className="label">{label} 可用 / 冻结</span>
      <span className="value">
        {balance ? `${balance.available} / ${balance.frozen}` : '—'}
      </span>
    </div>
  )
}

function BotCard({ bot, halted, busy, onAction, onFund, onSettings }) {
  const status = bot.status
  const canStart = (status === 'stopped' || status === 'error') && !halted
  const canPause = status === 'running'
  const canResume = status === 'paused'
  const canStop = status !== 'stopped' && status !== 'stopping'

  const balances = bot.balances || {}
  const active = bot.active_orders || []
  const logs = (bot.logs || []).slice(-8).reverse()

  return (
    <div className="bot-card top">
      <div className="bot-head">
        <div>
          <div className="bot-name">{bot.name}</div>
          <div className="bot-role">
            {ROLE_LABEL[bot.role] || bot.role} · {bot.symbol} · {bot.user_id}
          </div>
        </div>
        <StatusBadge status={status} />
      </div>

      <div className="bot-metrics">
        <div className="bot-metric">
          <span className="label">活动订单</span>
          <span className="value">{active.length}</span>
        </div>
        <div className="bot-metric">
          <span className="label">成交次数</span>
          <span className="value">{bot.fills}</span>
        </div>
        <div className="bot-metric">
          <span className="label">累计成交数量 (BTC)</span>
          <span className="value">{bot.filled_base}</span>
        </div>
        <div className="bot-metric">
          <span className="label">累计成交额 (USDT)</span>
          <span className="value">{bot.filled_quote}</span>
        </div>
        <BalanceCell label="USDT" balance={balances.USDT} />
        <BalanceCell label="BTC" balance={balances.BTC} />
        <div className="bot-metric">
          <span className="label">已下单 / 已撤单</span>
          <span className="value">
            {bot.orders_placed} / {bot.orders_canceled}
          </span>
        </div>
        <div className="bot-metric">
          <span className="label">风控拒绝</span>
          <span className="value">{bot.risk_rejections ?? 0}</span>
        </div>
        <div className="bot-metric">
          <span className="label">无对手盘等待</span>
          <span className="value">{bot.no_liquidity_waits ?? 0}</span>
        </div>
        <div className="bot-metric">
          <span className="label">IOC 余量撤单</span>
          <span className="value">{bot.ioc_canceled ?? 0}</span>
        </div>
        <div className="bot-metric">
          <span className="label">参数生效时间</span>
          <span className="value">{formatTime(bot.limits_updated_at)}</span>
        </div>
        <div className="bot-metric">
          <span className="label">最近心跳</span>
          <span className="value">{formatTime(bot.last_tick)}</span>
        </div>
      </div>

      <div className="bot-fund-bar">
        <span className="bot-fund-hint">管理端充值 · 真实 Ledger 入账</span>
        <span className="bot-fund-actions">
          <button
            type="button"
            className="btn btn-sm"
            disabled={busy}
            onClick={() => onSettings(bot)}
          >
            交易设置
          </button>
          <button
            type="button"
            className="btn btn-sm"
            disabled={busy}
            onClick={() => onFund(bot)}
          >
            充值
          </button>
        </span>
      </div>

      <div className="bot-section">
        <div className="bot-section-title">当前活动订单</div>
        {active.length === 0 ? (
          <div className="bot-empty">无活动订单</div>
        ) : (
          <table className="bot-table">
            <thead>
              <tr>
                <th>方向</th>
                <th className="num">价格</th>
                <th className="num">剩余</th>
                <th>状态</th>
              </tr>
            </thead>
            <tbody>
              {active.slice(0, 6).map((o) => (
                <tr key={o.order_id}>
                  <td className={o.side === 'BUY' ? 'up' : 'down'}>{o.side}</td>
                  <td className="num">{o.price}</td>
                  <td className="num">{o.remaining}</td>
                  <td>{o.status}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </div>

      <div className="bot-section">
        <div className="bot-section-title">最近运行日志</div>
        {logs.length === 0 ? (
          <div className="bot-empty">暂无日志</div>
        ) : (
          <ul className="bot-logs">
            {logs.map((entry, index) => (
              <li key={`${entry.time}-${index}`} className={`log-${entry.level}`}>
                <span className="log-time">{formatTime(entry.time)}</span>
                <span className="log-msg">{entry.message}</span>
              </li>
            ))}
          </ul>
        )}
        {bot.last_error ? (
          <div className="bot-error">最近错误：{bot.last_error}</div>
        ) : null}
      </div>

      <div className="bot-actions">
        <button
          type="button"
          className="btn primary btn-sm"
          disabled={!canStart || busy}
          onClick={() => onAction(bot.id, startBot)}
        >
          启动
        </button>
        <button
          type="button"
          className="btn btn-sm"
          disabled={!canPause || busy}
          onClick={() => onAction(bot.id, pauseBot)}
        >
          暂停
        </button>
        <button
          type="button"
          className="btn btn-sm"
          disabled={!canResume || busy}
          onClick={() => onAction(bot.id, resumeBot)}
        >
          恢复
        </button>
        <button
          type="button"
          className="btn danger btn-sm"
          disabled={!canStop || busy}
          onClick={() => onAction(bot.id, stopBot)}
        >
          停止
        </button>
      </div>
    </div>
  )
}

export default function BotCenter() {
  const [data, setData] = useState({ halted: false, bots: [] })
  const [loading, setLoading] = useState(true)
  const [error, setError] = useState('')
  const [actionMsg, setActionMsg] = useState('')
  const [busy, setBusy] = useState('')
  const [refreshKey, setRefreshKey] = useState(0)
  const [fundTarget, setFundTarget] = useState(null)
  const [settingsTarget, setSettingsTarget] = useState(null)

  const refresh = useCallback(() => setRefreshKey((k) => k + 1), [])

  useEffect(() => {
    let alive = true
    const controller = new AbortController()

    async function load() {
      try {
        const res = await listBots({ signal: controller.signal })
        if (!alive) {
          return
        }
        setData({ halted: Boolean(res?.halted), bots: res?.bots || [] })
        setError('')
      } catch (err) {
        if (alive && err?.name !== 'AbortError') {
          setError(err?.message || '无法获取 Bot 状态')
        }
      } finally {
        if (alive) {
          setLoading(false)
        }
      }
    }

    load()
    const timer = setInterval(load, POLL_MS)
    return () => {
      alive = false
      controller.abort()
      clearInterval(timer)
    }
  }, [refreshKey])

  const runAction = useCallback(
    async (id, fn) => {
      setBusy(id)
      setActionMsg('')
      try {
        await fn(id)
        setActionMsg(`操作成功：${id}`)
      } catch (err) {
        setActionMsg(`操作失败：${err?.message || err}`)
      } finally {
        setBusy('')
        refresh()
      }
    },
    [refresh]
  )

  // 打开充值弹窗：目标账户由运行时 Bot ID 映射为后端白名单账户，映射不上就不允许充值。
  const openFundDialog = useCallback((bot) => {
    const target = resolveBotFundTarget(bot)
    if (!target) {
      setActionMsg(`无法为 ${bot?.name || bot?.id || '该 Bot'} 充值：目标账户不在允许列表`)
      return
    }
    setActionMsg('')
    setFundTarget(target)
  }, [])

  const closeFundDialog = useCallback(() => setFundTarget(null), [])

  // 打开发易设置弹窗：目标就是当前卡片对应的运行时 Bot ID，不接受手填 ID。
  const openSettingsDialog = useCallback((bot) => {
    if (!bot?.id) {
      return
    }
    setActionMsg('')
    setSettingsTarget(bot)
  }, [])

  const closeSettingsDialog = useCallback(() => setSettingsTarget(null), [])

  const handleSettingsSaved = useCallback(
    (view) => {
      setActionMsg(`交易参数已保存：${view?.bot_id || ''}（下一轮策略生效）`)
      refresh()
    },
    [refresh]
  )

  // 充值成功：关闭弹窗 → 复用既有轮询机制立即重拉 Bot 快照（含真实余额）。
  const handleFunded = useCallback(
    ({ target, asset, amount }) => {
      setFundTarget(null)
      setActionMsg(describeFundingSuccess({ name: target.name, userId: target.userId, asset, amount }))
      refresh()
    },
    [refresh]
  )

  const handleStopAll = useCallback(async () => {
    setBusy('__all__')
    setActionMsg('')
    try {
      await stopAllBots()
      setActionMsg('已全局停止全部 Bot')
    } catch (err) {
      setActionMsg(`全局停止失败：${err?.message || err}`)
    } finally {
      setBusy('')
      refresh()
    }
  }, [refresh])

  const handleClearHalt = useCallback(async () => {
    setBusy('__halt__')
    try {
      await clearHalt()
      setActionMsg('已解除全局紧急停止')
    } catch (err) {
      setActionMsg(`解除失败：${err?.message || err}`)
    } finally {
      setBusy('')
      refresh()
    }
  }, [refresh])

  return (
    <div className="page">
      <div className="bot-toolbar">
        <div>
          <h1 className="page-title">Bot Center</h1>
          <p className="page-sub">
            三个 Bot 通过 FELIX 真实交易 API 与撮合引擎运行。状态来自后端，刷新页面不会丢失。
          </p>
        </div>
        <div className="bot-toolbar-actions">
          <button
            type="button"
            className="btn danger btn-sm"
            disabled={busy === '__all__'}
            onClick={handleStopAll}
          >
            全局紧急停止
          </button>
          {data.halted ? (
            <button
              type="button"
              className="btn btn-sm"
              disabled={busy === '__halt__'}
              onClick={handleClearHalt}
            >
              解除紧急停止
            </button>
          ) : null}
        </div>
      </div>

      {data.halted ? (
        <div className="bot-banner danger">
          全局紧急停止已生效：所有 Bot 已停止，启动请求将被拒绝，需先解除。
        </div>
      ) : null}

      {error ? <div className="bot-banner danger">{error}</div> : null}
      {actionMsg ? <div className="bot-banner info">{actionMsg}</div> : null}

      {loading && data.bots.length === 0 ? (
        <div className="bot-empty">正在加载 Bot 状态…</div>
      ) : (
        <div className="bot-grid">
          {data.bots.map((bot) => (
            <BotCard
              key={bot.id}
              bot={bot}
              halted={data.halted}
              busy={busy === bot.id}
              onAction={runAction}
              onFund={openFundDialog}
              onSettings={openSettingsDialog}
            />
          ))}
        </div>
      )}

      {fundTarget ? (
        <BotFundDialog target={fundTarget} onClose={closeFundDialog} onFunded={handleFunded} />
      ) : null}

      {settingsTarget ? (
        <BotSettingsDialog
          bot={settingsTarget}
          onClose={closeSettingsDialog}
          onSaved={handleSettingsSaved}
        />
      ) : null}
    </div>
  )
}
