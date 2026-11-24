import { useCallback, useEffect, useRef, useState } from 'react'
import { fundBot } from '../api/bot.js'
import {
  FUND_ASSETS,
  FUND_ASSET_PRECISION,
  FUND_DESCRIPTION_MAX_LEN,
  createSubmitLock,
  describeFundingError,
  newFundingRequestId,
  validateFundAmount,
} from '../utils/botFunding.js'
import { formatAmount } from '../utils/format.js'

/**
 * BotCenter 充值弹窗。
 *
 * 目标账户由父组件解析好的 target 决定（botId / userId / name），
 * 弹窗本身不接受任何 user_id 输入，避免目标账户混淆。
 *
 * request_id 生命周期：
 *   - 打开弹窗生成一个；
 *   - 修改资产/金额/说明视为新的一笔充值，重新生成；
 *   - 提交失败后原样重试沿用同一个（后端幂等去重）；
 *   - 409 不自动换 ID 重试。
 */
export default function BotFundDialog({ target, onClose, onFunded }) {
  const [asset, setAsset] = useState(FUND_ASSETS[0])
  const [amount, setAmount] = useState('')
  const [description, setDescription] = useState('')
  const [requestID, setRequestID] = useState(() => newFundingRequestId(target.botId))
  const [error, setError] = useState('')
  const [submitting, setSubmitting] = useState(false)

  // 硬提交锁：React 状态更新是异步的，仅靠 submitting 状态挡不住同一 tick 的连点。
  const lockRef = useRef(createSubmitLock())

  const requestClose = useCallback(() => {
    if (lockRef.current.isLocked()) {
      // 提交中禁止关闭，避免用户以为已取消而实际仍在入账。
      return
    }
    onClose()
  }, [onClose])

  useEffect(() => {
    function handleKeyDown(event) {
      if (event.key === 'Escape') {
        requestClose()
      }
    }
    window.addEventListener('keydown', handleKeyDown)
    return () => window.removeEventListener('keydown', handleKeyDown)
  }, [requestClose])

  const restartAttempt = useCallback(() => {
    if (lockRef.current.isLocked()) {
      return
    }
    setRequestID(newFundingRequestId(target.botId))
    setError('')
  }, [target.botId])

  function handleAssetChange(next) {
    if (lockRef.current.isLocked() || next === asset) {
      return
    }
    setAsset(next)
    restartAttempt()
  }

  function handleAmountChange(event) {
    setAmount(event.target.value)
    restartAttempt()
  }

  function handleDescriptionChange(event) {
    setDescription(event.target.value)
    restartAttempt()
  }

  async function handleSubmit(event) {
    event.preventDefault()
    // 先做本地校验（无副作用），校验不通过时不占用提交锁，用户可直接改完再提交。
    const validation = validateFundAmount(asset, amount)
    if (!validation.ok) {
      setError(validation.error)
      return
    }
    if (!lockRef.current.tryAcquire()) {
      // 已在提交中：连续点击不会产生第二次请求。
      return
    }

    setSubmitting(true)
    setError('')
    const submittedRequestID = requestID
    try {
      const result = await fundBot(target.botId, {
        asset,
        amount: validation.amount,
        requestID: submittedRequestID,
        description: description.trim(),
      })
      // 只在后端明确返回 funded 时视为成功，绝不假报成功。
      if (!result || result.status !== 'funded') {
        setError('充值结果未确认，请刷新后核对 Bot 余额')
        return
      }
      onFunded({
        result,
        target,
        asset,
        amount: validation.amount,
      })
    } catch (err) {
      setError(describeFundingError(err))
    } finally {
      lockRef.current.release()
      setSubmitting(false)
    }
  }

  const precision = FUND_ASSET_PRECISION[asset]
  const amountText = amount.trim()

  return (
    <div
      className="modal-overlay"
      role="presentation"
      onClick={(event) => {
        if (event.target === event.currentTarget) {
          requestClose()
        }
      }}
    >
      <form
        className="modal-card"
        role="dialog"
        aria-modal="true"
        aria-labelledby="bot-fund-title"
        onSubmit={handleSubmit}
      >
        <div className="modal-head">
          <div>
            <div className="modal-title" id="bot-fund-title">
              充值 {target.name}
            </div>
            <div className="modal-sub">
              目标账户 {target.userId} · 走真实 Ledger DEPOSIT 入账
            </div>
          </div>
          <button
            type="button"
            className="modal-close"
            onClick={requestClose}
            disabled={submitting}
            aria-label="关闭"
          >
            ×
          </button>
        </div>

        <div className="field">
          <div className="field-label">
            <span>资产</span>
            <span>BTC / USDT</span>
          </div>
          <div className="type-row">
            {FUND_ASSETS.map((item) => (
              <button
                key={item}
                type="button"
                className={`type-btn${item === asset ? ' active' : ''}`}
                disabled={submitting}
                onClick={() => handleAssetChange(item)}
              >
                {item}
              </button>
            ))}
          </div>
        </div>

        <div className="field">
          <div className="field-label">
            <span>充值金额</span>
            <span>最多 {precision} 位小数</span>
          </div>
          <div className="field-input">
            <input
              value={amount}
              onChange={handleAmountChange}
              disabled={submitting}
              inputMode="decimal"
              autoComplete="off"
              spellCheck={false}
              aria-label="充值金额"
              placeholder={asset === 'BTC' ? '0.10000000' : '100000'}
            />
            <span className="field-unit">{asset}</span>
          </div>
        </div>

        <div className="field">
          <div className="field-label">
            <span>充值说明</span>
            <span>可选，最多 {FUND_DESCRIPTION_MAX_LEN} 字</span>
          </div>
          <div className="field-input">
            <input
              value={description}
              onChange={handleDescriptionChange}
              disabled={submitting}
              maxLength={FUND_DESCRIPTION_MAX_LEN}
              autoComplete="off"
              aria-label="充值说明"
              placeholder="Demo funding"
            />
          </div>
        </div>

        <div className="modal-summary">
          <div className="modal-row">
            <span className="label">目标 Bot</span>
            <span className="value">{target.name}</span>
          </div>
          <div className="modal-row">
            <span className="label">目标账户</span>
            <span className="value mono">{target.userId}</span>
          </div>
          <div className="modal-row">
            <span className="label">资产类型</span>
            <span className="value mono">{asset}</span>
          </div>
          <div className="modal-row">
            <span className="label">充值金额</span>
            <span className="value mono">
              {amountText ? `${formatAmount(amountText)} ${asset}` : '—'}
            </span>
          </div>
          <div className="modal-row">
            <span className="label">request_id</span>
            <span className="value mono modal-request-id">{requestID}</span>
          </div>
        </div>

        {error ? <div className="modal-error">{error}</div> : null}

        <div className="modal-actions">
          <button type="button" className="btn btn-sm" onClick={requestClose} disabled={submitting}>
            取消
          </button>
          <button type="submit" className="btn primary btn-sm" disabled={submitting}>
            {submitting ? '充值中…' : '确认充值'}
          </button>
        </div>
      </form>
    </div>
  )
}
