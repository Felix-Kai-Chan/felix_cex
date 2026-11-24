import { request } from './trade.js'
import { SEPOLIA_CHAIN_ID } from '../utils/ethereum.js'

export const DEPOSIT_PAGE_SIZE = 20
export const DEPOSIT_REFRESH_INTERVAL_MS = 15000

export async function listDeposits({ page = 1, limit = DEPOSIT_PAGE_SIZE, signal } = {}) {
  const payload = await request('/api/v1/me/deposits', {
    params: { page, limit },
    signal,
  })
  return {
    items: Array.isArray(payload?.items) ? payload.items : [],
    page: Number.isInteger(payload?.page) ? payload.page : page,
    limit: Number.isInteger(payload?.limit) ? payload.limit : limit,
    total: Number.isFinite(payload?.total) ? payload.total : 0,
  }
}

export const DEPOSIT_STATUS_LABELS = Object.freeze({
  DETECTED: '已检测，等待确认',
  CONFIRMING: '链上确认中',
  CREDITED: '充值成功，已入账',
  UNMATCHED: '未匹配钱包',
  PRECISION_UNSUPPORTED: '金额精度不支持',
  FAILED: '充值处理失败',
  REORGED: '链上交易发生重组，充值未入账',
})

export function depositStatusLabel(status) {
  const key = String(status || '').toUpperCase()
  return DEPOSIT_STATUS_LABELS[key] || `未知状态（${key || 'UNKNOWN'}）`
}

export function hasPendingDeposits(items) {
  return items.some((item) => ['DETECTED', 'CONFIRMING'].includes(String(item.status || '').toUpperCase()))
}

/** 公共链配置：无需登录，供充值页读取统一收款地址、链 ID 与确认数。 */
export async function getChainConfig({ signal } = {}) {
  const payload = await request('/api/v1/public/chain-config', { auth: false, signal })
  return {
    chainId: Number.isInteger(payload?.chain_id) ? payload.chain_id : null,
    networkName: typeof payload?.network_name === 'string' ? payload.network_name : '',
    receiveAddress: typeof payload?.receive_address === 'string' ? payload.receive_address : '',
    nativeAsset: typeof payload?.native_asset === 'string' ? payload.native_asset : '',
    confirmations: Number.isInteger(payload?.confirmations) ? payload.confirmations : null,
    configured: payload?.configured === true,
    // 提款可用性与「收款地址是否配置」是两件事：私钥缺失或不匹配时地址仍然正确，
    // 但提款服务关闭。旧后端不下发该字段时按「未明确关闭」处理，避免误报。
    withdrawalEnabled: payload?.withdrawal_enabled !== false,
    withdrawalDisabledReason:
      typeof payload?.withdrawal_disabled_reason === 'string' ? payload.withdrawal_disabled_reason : '',
  }
}

/** 公共配置可用性：地址已规范化、链 ID 为 Sepolia、configured 为 true。 */
export function chainConfigUsable(config) {
  if (!config || !config.configured) return false
  if (!config.receiveAddress) return false
  if (config.chainId !== SEPOLIA_CHAIN_ID) return false
  return true
}

export function chainConfigUnavailableMessage(config) {
  if (!config) return '正在加载充值配置，请稍候。'
  if (!config.configured) return '充值功能暂不可用：后端尚未正确配置 Sepolia 收款地址。'
  if (!config.receiveAddress) return '充值地址未配置，充值功能暂不可用。'
  if (config.chainId !== SEPOLIA_CHAIN_ID) return '后端链 ID 与前端不一致，充值功能暂不可用。'
  return ''
}

/**
 * 提款可用性提示：与「收款地址未配置」严格区分。
 * 收款地址正确但提款私钥缺失/不匹配时，必须展示后端给出的安全原因。
 */
export function withdrawalUnavailableMessage(config) {
  if (!config) return '正在加载提款配置，请稍候。'
  if (config.withdrawalEnabled !== false) return ''
  return config.withdrawalDisabledReason || '提款功能暂未启用：后端提款私钥未配置或与收款地址不匹配。'
}
