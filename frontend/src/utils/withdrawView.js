// ETH 提款页面的纯视图模型：不含 React、不含 API 请求，便于用 node:test 验证。
//
// 余额金额均为后端返回的十进制字符串（ETH：1e8 精度），全部按字符串处理，
// 绝不对带小数的字符串直接调用 BigInt。

import { parseETHAmount } from './ethAmount.js'
import { formatDecimal } from './format.js'

const ETH_DIGITS = 8

export function formatETHAmount(value) {
  if (value === null || value === undefined || value === '') return '—'
  return formatDecimal(String(value), { fractionDigits: ETH_DIGITS, fixed: true })
}

export function parseETHUnits(text) {
  if (!text) return 0n
  const parsed = parseETHAmount(text)
  return parsed ? parsed.units : 0n
}

export function canUseMaxAvailable({ balanceLoading, balanceError, available }) {
  if (balanceLoading || balanceError) return false
  return parseETHUnits(available) > 0n
}

export function maxAvailableAmount(available) {
  return formatDecimal(available ?? '0', { fractionDigits: ETH_DIGITS, fixed: true, group: false })
}

export function resolveHistoryState({ historyLoading, historyError, items }) {
  if (historyLoading) return 'loading'
  if (historyError) return 'error'
  if (!items || items.length === 0) return 'empty'
  return 'ready'
}

export function resolveBalanceValues({ available, frozen, total, balanceLoading, balanceError }) {
  const placeholder = '—'
  const ready = !balanceLoading && !balanceError && available != null && frozen != null && total != null
  return {
    available: ready ? formatETHAmount(available) : placeholder,
    frozen: ready ? formatETHAmount(frozen) : placeholder,
    total: ready ? formatETHAmount(total) : placeholder,
  }
}

export function normalizeAddress(address) {
  return String(address || '').trim().toLowerCase()
}

export function isSameAddress(a, b) {
  const na = normalizeAddress(a)
  const nb = normalizeAddress(b)
  return Boolean(na) && Boolean(nb) && na === nb
}

/** 选择提款目标地址：按 ID 升序取第一条符合条件的 Sepolia 用户钱包。
 * 平台固定资金钱包（platformAddress）即使残留在列表中也会被跳过，绝不作为提款目标。
 */
export function selectWithdrawalTarget(wallets, { chainId, platformAddress } = {}) {
  const list = Array.isArray(wallets) ? wallets : []
  for (const item of list) {
    if (!item || item.chain_id !== chainId || !item.address) continue
    if (platformAddress && isSameAddress(item.address, platformAddress)) continue
    return item.address
  }
  return ''
}

/** 判断地址是否属于当前用户的有效绑定（排除平台固定资金钱包）。 */
export function isWalletBoundToAccount(wallets, { address, chainId, platformAddress } = {}) {
  if (!address) return false
  const list = Array.isArray(wallets) ? wallets : []
  return list.some(
    (item) =>
      item &&
      item.chain_id === chainId &&
      isSameAddress(item.address, address) &&
      !(platformAddress && isSameAddress(item.address, platformAddress)),
  )
}

/** 只读展示用：提款目标钱包的绑定状态。
 * MetaMask 地址仅用于展示当前账户与网络状态，不再作为提款提交的门槛。
 */
export function resolveWalletBindingState({ boundAddress, metamaskAddress, walletLoading }) {
  if (walletLoading) {
    return { kind: 'loading', text: '正在读取已绑定钱包…', displayAddress: '' }
  }
  if (!boundAddress) {
    return {
      kind: 'none',
      text: '当前账户尚未绑定 Sepolia 钱包，请先在充值页完成签名绑定',
      displayAddress: '',
    }
  }
  const connected = Boolean(metamaskAddress)
  const matches = connected && isSameAddress(metamaskAddress, boundAddress)
  if (!connected) {
    return { kind: 'unconnected', text: 'MetaMask 尚未连接，提款目标仍为已绑定地址', displayAddress: boundAddress }
  }
  if (!matches) {
    return {
      kind: 'notice',
      text: 'MetaMask 当前地址与提款目标不同；提款仍会发送到已绑定地址，不影响提交。',
      displayAddress: boundAddress,
    }
  }
  return { kind: 'ok', text: '当前钱包已绑定此 FELIX 账户，可作为提款目标', displayAddress: boundAddress }
}

/** 金额归一化为内部单位 BigInt。
 * 已经解析过的 BigInt 必须原样返回：再次调用 parseETHUnits 会因入参不是字符串
 * 而退回 0n，导致可用余额被当成 0、任何金额都误报「可用余额不足」。
 */
function toUnits(value) {
  if (typeof value === 'bigint') {
    return value
  }
  return parseETHUnits(value)
}

/** 提款提交前的门禁校验（纯前端校验，后端仍会独立校验）。
 * units / availableUnits 均为 1e8 精度内部单位（可为 BigInt 或十进制字符串）。
 * configured 只代表「收款地址是否配置」；withdrawalEnabled 代表「提款服务是否真正可用」，
 * 两者必须分开判断，否则私钥缺失会被误报成收款地址缺失。
 */
export function resolveWithdrawalSubmitError({
  configured,
  withdrawalEnabled = true,
  withdrawalDisabledReason = '',
  boundAddress,
  units,
  availableUnits,
}) {
  if (!configured) {
    return '提款功能暂不可用：后端尚未正确配置 Sepolia 收款地址。'
  }
  if (withdrawalEnabled === false) {
    return withdrawalDisabledReason || '提款功能暂未启用：后端提款私钥未配置或与收款地址不匹配。'
  }
  if (!boundAddress) {
    return '当前账户尚未绑定可提款的 Sepolia 钱包，请先在充值页完成签名绑定'
  }
  if (toUnits(units) > toUnits(availableUnits)) {
    return '可用余额不足'
  }
  return ''
}

/** 面向提款表单的金额校验：返回可直接展示的错误文案，合法时返回空字符串。 */
export function validateWithdrawalAmount(value) {
  const text = typeof value === 'string' ? value.trim() : ''
  if (!text) {
    return '请输入提款金额'
  }
  if (/[eE]/.test(text)) {
    return '不支持科学计数法，请使用普通小数格式'
  }
  if (/^[+-]/.test(text)) {
    return '金额必须为正数'
  }
  if (text.includes('.')) {
    const fraction = text.slice(text.indexOf('.') + 1)
    if (fraction.length > ETH_DIGITS) {
      return `最多支持 ${ETH_DIGITS} 位小数（ETH 内部精度为 1e-${ETH_DIGITS}）`
    }
  }
  const parsed = parseETHAmount(text)
  if (!parsed) {
    // 形如 "0" / "0.000" 的零金额属于合法数字但不可提款，单独给出明确提示。
    if (/^\d+(?:\.\d+)?$/.test(text)) {
      return '提款金额必须大于 0'
    }
    return '金额格式非法'
  }
  if (parsed.units <= 0n) {
    return '提款金额必须大于 0'
  }
  return ''
}
