import { useCallback, useEffect, useRef, useState } from 'react'
import { getBotLimits, resetBotLimits, updateBotLimits } from '../api/bot.js'
import { changedFields, fieldsForRole, limitsToForm, validateForm } from '../utils/botParams.js'
import { formatDecimal, EMPTY_PLACEHOLDER } from '../utils/format.js'

// 提交锁：React 的 submitting 状态更新是异步的，仅靠它挡不住同一 tick 的连点。
function createLock() {
  let locked = false
  return {
    tryAcquire() {
      if (locked) {
        return false
      }
      locked = true
      return true
    },
    release() {
      locked = false
    },
    isLocked() {
      return locked
    },
  }
}

function formatTime(value) {
  if (!value) {
    return EMPTY_PLACEHOLDER
  }
  const ms = Date.parse(value)
  if (!Number.isFinite(ms)) {
    return EMPTY_PLACEHOLDER
  }
  return new Date(ms).toLocaleString('zh-CN', { hour12: false })
}

function displayValue(field, value) {
  const text = String(value ?? '').trim()
  if (text === '') {
    return EMPTY_PLACEHOLDER
  }
  if (field.kind === 'int') {
    return text
  }
  return formatDecimal(text, { group: false, placeholder: EMPTY_PLACEHOLDER })
}

/**
 * BotCenter 交易设置弹窗。
 *
 * 打开时从后端读取当前生效配置；保存后由后端完成「校验 → 落库 → 热更新」，
 * 前端只在收到 200 响应后提示成功，绝不提前宣称已生效。
 */
export default function BotSettingsDialog({ bot, onClose, onSaved }) {
  const role = bot?.role || ''
  const fields = fieldsForRole(role)

  const [form, setForm] = useState({})
  const [defaults, setDefaults] = useState(null)
  const [loading, setLoading] = useState(true)
  const [loadError, setLoadError] = useState('')
  const [fieldErrors, setFieldErrors] = useState({})
  const [submitError, setSubmitError] = useState('')
  const [success, setSuccess] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const [updatedAt, setUpdatedAt] = useState('')

  const lockRef = useRef(createLock())

  const load = useCallback(async () => {
    setLoading(true)
    setLoadError('')
    try {
      const view = await getBotLimits(bot.id)
      setForm(limitsToForm(view?.limits, role))
      setDefaults(view?.defaults || null)
      setUpdatedAt(view?.updated_at || '')
    } catch (err) {
      setLoadError(err?.message || '读取 Bot 参数失败')
    } finally {
      setLoading(false)
    }
  }, [bot?.id, role])

  useEffect(() => {
    load()
  }, [load])

  const requestClose = useCallback(() => {
    if (lockRef.current.isLocked()) {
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

  function handleChange(key, value) {
    setForm((prev) => ({ ...prev, [key]: value }))
    setFieldErrors((prev) => {
      if (!prev[key]) {
        return prev
      }
      const next = { ...prev }
      delete next[key]
      return next
    })
    setSubmitError('')
    setSuccess('')
  }

  async function handleSubmit(event) {
    event.preventDefault()
    const validation = validateForm(form, role)
    if (!validation.ok) {
      setFieldErrors(validation.errors)
      setSubmitError('请先修正标红的参数')
      return
    }
    if (!lockRef.current.tryAcquire()) {
      return
    }
    setSubmitting(true)
    setSubmitError('')
    setSuccess('')
    try {
      const view = await updateBotLimits(bot.id, validation.payload)
      setForm(limitsToForm(view?.limits, role))
      setDefaults(view?.defaults || defaults)
      setUpdatedAt(view?.updated_at || '')
      setFieldErrors({})
      setSuccess('参数已保存并生效（无需重启 Bot）')
      if (typeof onSaved === 'function') {
        onSaved(view)
      }
    } catch (err) {
      setSubmitError(err?.message || '保存失败')
    } finally {
      lockRef.current.release()
      setSubmitting(false)
    }
  }

  async function handleReset() {
    if (!lockRef.current.tryAcquire()) {
      return
    }
    setSubmitting(true)
    setSubmitError('')
    setSuccess('')
    try {
      const view = await resetBotLimits(bot.id)
      setForm(limitsToForm(view?.limits, role))
      setDefaults(view?.defaults || defaults)
      setUpdatedAt(view?.updated_at || '')
      setFieldErrors({})
      setSuccess('已恢复默认参数并生效')
      if (typeof onSaved === 'function') {
        onSaved(view)
      }
    } catch (err) {
      setSubmitError(err?.message || '恢复默认失败')
    } finally {
      lockRef.current.release()
      setSubmitting(false)
    }
  }

  const modified = defaults ? changedFields(form, defaults, role) : []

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
        className="modal-card modal-wide"
        role="dialog"
        aria-modal="true"
        aria-labelledby="bot-settings-title"
        onSubmit={handleSubmit}
      >
        <div className="modal-head">
          <div>
            <div className="modal-title" id="bot-settings-title">
              交易设置 · {bot.name}
            </div>
            <div className="modal-sub">
              账户 {bot.user_id || '—'} · 保存后下一轮策略立即生效，无需重启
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

        {loading ? (
          <div className="modal-hint">正在读取当前参数…</div>
        ) : loadError ? (
          <div className="modal-error">{loadError}</div>
        ) : (
          <>
            <div className="bot-settings-grid">
              {fields.map((field) => (
                <label className="bot-field" key={field.key}>
                  <span className="bot-field-label">
                    {field.label}
                    <span className="bot-field-unit">{field.unit}</span>
                  </span>
                  <input
                    value={form[field.key] ?? ''}
                    onChange={(event) => handleChange(field.key, event.target.value)}
                    disabled={submitting}
                    inputMode={field.kind === 'int' ? 'numeric' : 'decimal'}
                    autoComplete="off"
                    spellCheck={false}
                    aria-label={field.label}
                  />
                  {fieldErrors[field.key] ? (
                    <span className="bot-field-error">{fieldErrors[field.key]}</span>
                  ) : (
                    <span className="bot-field-hint">
                      默认 {displayValue(field, defaults?.[field.key])}
                    </span>
                  )}
                </label>
              ))}
            </div>

            <div className="modal-summary">
              <div className="modal-row">
                <span className="label">生效时间</span>
                <span className="value mono">{formatTime(updatedAt)}</span>
              </div>
              <div className="modal-row">
                <span className="label">相对默认值</span>
                <span className="value mono">
                  {modified.length === 0 ? '全部为默认值' : `已修改 ${modified.length} 项`}
                </span>
              </div>
            </div>

            {submitError ? <div className="modal-error">{submitError}</div> : null}
            {success ? <div className="modal-ok">{success}</div> : null}

            <div className="modal-actions">
              <button
                type="button"
                className="btn btn-sm"
                onClick={handleReset}
                disabled={submitting}
              >
                恢复默认
              </button>
              <button type="button" className="btn btn-sm" onClick={requestClose} disabled={submitting}>
                关闭
              </button>
              <button type="submit" className="btn primary btn-sm" disabled={submitting}>
                {submitting ? '保存中…' : '保存'}
              </button>
            </div>
          </>
        )}
      </form>
    </div>
  )
}
