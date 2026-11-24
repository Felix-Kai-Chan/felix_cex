import { request } from './trade.js'

export const SEPOLIA_CHAIN_ID = 11155111
export const SEPOLIA_CHAIN_ID_HEX = '0xaa36a7'
export const SEPOLIA_CHAIN_NAME = 'Sepolia Testnet'

export async function createWalletChallenge({ address, chainId = SEPOLIA_CHAIN_ID }, { signal } = {}) {
  if (!address) {
    throw new Error('钱包地址不能为空')
  }
  return request('/api/v1/me/wallet/challenge', {
    method: 'POST',
    body: { address, chain_id: chainId },
    signal,
  })
}

export async function bindWallet({ challengeId, address, signature, chainId = SEPOLIA_CHAIN_ID }, { signal } = {}) {
  if (!challengeId || !address || !signature) {
    throw new Error('钱包绑定参数不完整')
  }
  return request('/api/v1/me/wallet/bind', {
    method: 'POST',
    body: {
      challenge_id: challengeId,
      address,
      signature,
      chain_id: chainId,
    },
    signal,
  })
}

export async function listWallets({ signal } = {}) {
  const payload = await request('/api/v1/me/wallets', { signal })
  return Array.isArray(payload?.wallets) ? payload.wallets : []
}

export async function unbindWallet(id, { signal } = {}) {
  return request(`/api/v1/me/wallets/${encodeURIComponent(id)}`, { method: 'DELETE', signal })
}
