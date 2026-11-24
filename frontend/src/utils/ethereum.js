// Sepolia 与 EIP-1193 钱包工具。
//
// 设计取舍：本项目没有引入 ethers / web3.js，MetaMask 交互全部基于浏览器注入的
// EIP-1193 Provider，避免为「读取账户 + personal_sign + 发一笔原生转账」引入整套 SDK。
// 所有金额换算都在 ./ethAmount.js 中以 BigInt 完成，本文件不参与金额运算。

export const SEPOLIA_CHAIN_ID = 11155111
export const SEPOLIA_CHAIN_ID_HEX = '0xaa36a7'
export const SEPOLIA_CHAIN_NAME = 'Sepolia Testnet'
export const SEPOLIA_RPC_URL = 'https://rpc.sepolia.org'
export const SEPOLIA_BLOCK_EXPLORER = 'https://sepolia.etherscan.io'

export const WALLET_ERROR_CODE = Object.freeze({
  notInstalled: 'wallet_not_installed',
  rejected: 'wallet_rejected',
  wrongNetwork: 'wallet_wrong_network',
  switchFailed: 'wallet_switch_failed',
  rpcError: 'wallet_rpc_error',
})

export class WalletError extends Error {
  constructor(message, { code = WALLET_ERROR_CODE.rpcError, cause } = {}) {
    super(message)
    this.name = 'WalletError'
    this.code = code
    if (cause !== undefined) {
      this.cause = cause
    }
  }
}

/**
 * 读取浏览器注入的 EIP-1193 Provider。
 * @param {any} [target] 便于测试注入；默认读取 window
 * @returns {{request: Function} | null}
 */
export function getInjectedProvider(target = globalThis.window) {
  const provider = target?.ethereum
  if (provider && typeof provider.request === 'function') {
    return provider
  }
  return null
}

/** 校验 0x + 40 位十六进制地址。 */
export function isValidEVMAddress(value) {
  return typeof value === 'string' && /^0x[0-9a-fA-F]{40}$/.test(value.trim())
}

/** 地址比较：大小写不敏感。 */
export function sameAddress(a, b) {
  if (!isValidEVMAddress(a) || !isValidEVMAddress(b)) {
    return false
  }
  return a.trim().toLowerCase() === b.trim().toLowerCase()
}

/**
 * 归一化 chainId：MetaMask 可能返回 '0xaa36a7'、'11155111' 或 number。
 * @returns {number | null} 无法解析时返回 null
 */
export function normalizeChainId(value) {
  if (typeof value === 'number') {
    return Number.isSafeInteger(value) && value > 0 ? value : null
  }
  if (typeof value !== 'string') {
    return null
  }
  const text = value.trim()
  if (!text) {
    return null
  }
  if (/^0x[0-9a-fA-F]+$/.test(text)) {
    const parsed = Number.parseInt(text, 16)
    return Number.isSafeInteger(parsed) && parsed > 0 ? parsed : null
  }
  if (/^\d+$/.test(text)) {
    const parsed = Number.parseInt(text, 10)
    return Number.isSafeInteger(parsed) && parsed > 0 ? parsed : null
  }
  return null
}

/** 是否处于 Sepolia。 */
export function isSepoliaChain(chainId) {
  return normalizeChainId(chainId) === SEPOLIA_CHAIN_ID
}

/** 把 MetaMask 错误归一化为可展示的 WalletError。 */
export function describeWalletError(error, fallback = '钱包操作失败') {
  if (error instanceof WalletError) {
    return error
  }
  const rawCode = error?.code
  if (rawCode === 4001 || rawCode === 'ACTION_REJECTED') {
    return new WalletError('你在钱包中取消了操作', { code: WALLET_ERROR_CODE.rejected, cause: error })
  }
  if (rawCode === 4902) {
    return new WalletError('钱包中尚未添加 Sepolia 网络', { code: WALLET_ERROR_CODE.wrongNetwork, cause: error })
  }
  const message = typeof error?.message === 'string' && error.message ? error.message : fallback
  return new WalletError(message, { code: WALLET_ERROR_CODE.rpcError, cause: error })
}

function describeRequestError(error) {
  // EIP-1193 允许 provider 抛出带 code 的对象；优先使用规范化文案。
  if (error && (error.code === 4001 || error.code === 4902)) {
    return describeWalletError(error)
  }
  return describeWalletError(error)
}

/**
 * 请求连接钱包，返回当前地址与 chainId。
 * @returns {Promise<{ address: string, chainId: number | null }>}
 */
export async function connectWallet(provider) {
  if (!provider) {
    throw new WalletError('未检测到 MetaMask，请先安装浏览器钱包插件', {
      code: WALLET_ERROR_CODE.notInstalled,
    })
  }
  let accounts
  try {
    accounts = await provider.request({ method: 'eth_requestAccounts' })
  } catch (error) {
    throw describeRequestError(error)
  }
  const address = Array.isArray(accounts) ? accounts[0] : null
  if (!isValidEVMAddress(address)) {
    throw new WalletError('钱包未返回有效地址', { code: WALLET_ERROR_CODE.rpcError })
  }
  const rawChainId = await readChainId(provider)
  return { address, chainId: normalizeChainId(rawChainId) }
}

/** 只读当前 chainId，不触发授权弹窗。 */
export async function readChainId(provider) {
  try {
    return await provider.request({ method: 'eth_chainId' })
  } catch (error) {
    throw describeRequestError(error)
  }
}

/** 只读当前账户（未授权时返回空数组）。 */
export async function readAccounts(provider) {
  if (!provider) {
    return []
  }
  try {
    const accounts = await provider.request({ method: 'eth_accounts' })
    return Array.isArray(accounts) ? accounts.filter(isValidEVMAddress) : []
  } catch {
    return []
  }
}

const SEPOLIA_CHAIN_PARAMS = {
  chainId: SEPOLIA_CHAIN_ID_HEX,
  chainName: SEPOLIA_CHAIN_NAME,
  nativeCurrency: { name: 'Sepolia Ether', symbol: 'ETH', decimals: 18 },
  rpcUrls: [SEPOLIA_RPC_URL],
  blockExplorerUrls: [SEPOLIA_BLOCK_EXPLORER],
}

/** 请求钱包切换到 Sepolia；遇到 4902（未添加网络）时再尝试添加。 */
export async function switchToSepolia(provider) {
  if (!provider) {
    throw new WalletError('未检测到 MetaMask，请先安装浏览器钱包插件', {
      code: WALLET_ERROR_CODE.notInstalled,
    })
  }
  try {
    await provider.request({
      method: 'wallet_switchEthereumChain',
      params: [{ chainId: SEPOLIA_CHAIN_ID_HEX }],
    })
  } catch (error) {
    const code = error?.code
    if (code === 4902 || code === -32603) {
      try {
        await provider.request({
          method: 'wallet_addEthereumChain',
          params: [SEPOLIA_CHAIN_PARAMS],
        })
      } catch (addError) {
        throw new WalletError('添加 Sepolia 网络失败，请在 MetaMask 中手动添加后重试', {
          code: WALLET_ERROR_CODE.switchFailed,
          cause: addError,
        })
      }
    } else if (code === 4001) {
      throw new WalletError('你拒绝了切换网络请求', { code: WALLET_ERROR_CODE.rejected, cause: error })
    } else {
      throw new WalletError('切换网络失败，请手动在 MetaMask 中切换到 Sepolia', {
        code: WALLET_ERROR_CODE.switchFailed,
        cause: error,
      })
    }
  }
  const chainId = normalizeChainId(await readChainId(provider))
  if (chainId !== SEPOLIA_CHAIN_ID) {
    throw new WalletError('当前网络不是 Sepolia，请手动切换后重试', {
      code: WALLET_ERROR_CODE.wrongNetwork,
    })
  }
}

/**
 * 对服务端返回的 message 执行 personal_sign。
 * @param {{request: Function}} provider
 * @param {string} message 后端 challenge 原文，前端不得修改或自行生成
 * @param {string} address
 * @returns {Promise<string>} 0x 前缀签名
 */
export async function personalSign(provider, message, address) {
  if (!provider) {
    throw new WalletError('未检测到 MetaMask，请先安装浏览器钱包插件', {
      code: WALLET_ERROR_CODE.notInstalled,
    })
  }
  if (typeof message !== 'string' || !message.trim()) {
    throw new WalletError('缺少服务端签名消息', { code: WALLET_ERROR_CODE.rpcError })
  }
  if (!isValidEVMAddress(address)) {
    throw new WalletError('钱包地址无效', { code: WALLET_ERROR_CODE.rpcError })
  }
  const hexMessage = messageToHex(message)
  try {
    const signature = await provider.request({
      method: 'personal_sign',
      params: [hexMessage, address],
    })
    if (typeof signature !== 'string' || !/^0x[0-9a-fA-F]{130}$/.test(signature.trim())) {
      throw new WalletError('钱包返回的签名格式非法', { code: WALLET_ERROR_CODE.rpcError })
    }
    return signature.trim()
  } catch (error) {
    throw describeRequestError(error)
  }
}

/** UTF-8 字符串 → 0x 十六进制，避免非 ASCII 消息被钱包端错误编码。 */
export function messageToHex(message) {
  const encoder = new TextEncoder()
  const bytes = encoder.encode(message)
  let hex = '0x'
  for (const byte of bytes) {
    hex += byte.toString(16).padStart(2, '0')
  }
  return hex
}

/**
 * 发送原生 ETH 转账。
 * @param {{request: Function}} provider
 * @param {{from: string, to: string, valueWeiHex: string}} params
 * @returns {Promise<string>} 交易哈希
 */
export async function sendNativeETH(provider, { from, to, valueWeiHex }) {
  if (!provider) {
    throw new WalletError('未检测到 MetaMask，请先安装浏览器钱包插件', {
      code: WALLET_ERROR_CODE.notInstalled,
    })
  }
  if (!isValidEVMAddress(from) || !isValidEVMAddress(to)) {
    throw new WalletError('转账地址无效', { code: WALLET_ERROR_CODE.rpcError })
  }
  if (typeof valueWeiHex !== 'string' || !/^0x[0-9a-fA-F]+$/.test(valueWeiHex)) {
    throw new WalletError('转账金额格式非法', { code: WALLET_ERROR_CODE.rpcError })
  }
  try {
    const txHash = await provider.request({
      method: 'eth_sendTransaction',
      params: [{ from, to, value: valueWeiHex }],
    })
    if (typeof txHash !== 'string' || !/^0x[0-9a-fA-F]{64}$/.test(txHash.trim())) {
      throw new WalletError('钱包未返回有效交易哈希', { code: WALLET_ERROR_CODE.rpcError })
    }
    return txHash.trim()
  } catch (error) {
    throw describeRequestError(error)
  }
}

/** Sepolia Etherscan 交易链接。 */
export function etherscanTxUrl(txHash) {
  const hash = typeof txHash === 'string' ? txHash.trim() : ''
  if (!/^0x[0-9a-fA-F]{64}$/.test(hash)) {
    return ''
  }
  return `${SEPOLIA_BLOCK_EXPLORER}/tx/${hash}`
}

/** 订阅 provider 事件，返回取消订阅函数。 */
export function subscribeProvider(provider, event, handler) {
  if (!provider || typeof handler !== 'function') {
    return () => {}
  }
  if (typeof provider.on === 'function') {
    provider.on(event, handler)
    return () => {
      if (typeof provider.removeListener === 'function') {
        provider.removeListener(event, handler)
        return
      }
      if (typeof provider.off === 'function') {
        provider.off(event, handler)
      }
    }
  }
  // 老式 Provider 使用 addListener/removeListener。
  if (typeof provider.addListener === 'function') {
    provider.addListener(event, handler)
    return () => {
      if (typeof provider.removeListener === 'function') {
        provider.removeListener(event, handler)
      }
    }
  }
  return () => {}
}
