import { describe, test } from 'node:test'
import assert from 'node:assert'
import {
  depositStatusLabel,
  hasPendingDeposits,
  getChainConfig,
  chainConfigUsable,
  chainConfigUnavailableMessage,
  withdrawalUnavailableMessage,
} from '../api/deposit.js'

describe('depositStatusLabel', () => {
  test('映射后端全部已知状态', () => {
    assert.strictEqual(depositStatusLabel('DETECTED'), '已检测，等待确认')
    assert.strictEqual(depositStatusLabel('CONFIRMING'), '链上确认中')
    assert.strictEqual(depositStatusLabel('CREDITED'), '充值成功，已入账')
    assert.strictEqual(depositStatusLabel('UNMATCHED'), '未匹配钱包')
    assert.strictEqual(depositStatusLabel('PRECISION_UNSUPPORTED'), '金额精度不支持')
    assert.strictEqual(depositStatusLabel('FAILED'), '充值处理失败')
    assert.strictEqual(depositStatusLabel('REORGED'), '链上交易发生重组，充值未入账')
  })
  test('未知状态安全降级而不崩溃', () => {
    assert.strictEqual(depositStatusLabel(null), '未知状态（UNKNOWN）')
    assert.strictEqual(depositStatusLabel('WEIRD_STATUS'), '未知状态（WEIRD_STATUS）')
    assert.strictEqual(depositStatusLabel('detected'), '已检测，等待确认')
  })
})

describe('hasPendingDeposits', () => {
  test('识别未终态记录', () => {
    assert.strictEqual(hasPendingDeposits([{ status: 'DETECTED' }]), true)
    assert.strictEqual(hasPendingDeposits([{ status: 'CONFIRMING' }]), true)
    assert.strictEqual(hasPendingDeposits([{ status: 'CREDITED' }]), false)
    assert.strictEqual(hasPendingDeposits([]), false)
  })
})


// 链配置接口与可用性判断：使用 fetch 桩，不联网。
const configCalls = []
let configNextResponse = null

globalThis.fetch = async (url, options) => {
  configCalls.push({ url, options })
  const spec = typeof configNextResponse === 'function'
    ? configNextResponse(url, options)
    : configNextResponse
  if (spec instanceof Error) {
    throw spec
  }
  return {
    status: spec.status,
    ok: spec.status >= 200 && spec.status < 300,
    text: async () => (spec.body === undefined ? '' : JSON.stringify(spec.body)),
  }
}

test('getChainConfig 将后端配置映射为前端字段', async () => {
  configNextResponse = {
    status: 200,
    body: {
      chain_id: 11155111,
      network_name: 'Sepolia Testnet',
      receive_address: '0x52908400098527886E0F7030069857D2E4169EE7',
      native_asset: 'ETH',
      confirmations: 12,
      configured: true,
    },
  }
  const config = await getChainConfig()
  assert.strictEqual(config.chainId, 11155111)
  assert.strictEqual(config.networkName, 'Sepolia Testnet')
  assert.strictEqual(config.receiveAddress, '0x52908400098527886E0F7030069857D2E4169EE7')
  assert.strictEqual(config.nativeAsset, 'ETH')
  assert.strictEqual(config.confirmations, 12)
  assert.strictEqual(config.configured, true)
  assert.strictEqual(configCalls.length, 1)
  assert.strictEqual(configCalls[0].url.endsWith('/api/v1/public/chain-config'), true)
  assert.strictEqual(configCalls[0].options.headers.Authorization, undefined)
})

test('getChainConfig 未配置时 configured 为 false 且地址为空', async () => {
  configNextResponse = {
    status: 200,
    body: { chain_id: 11155111, network_name: 'Sepolia Testnet', receive_address: '', native_asset: 'ETH', confirmations: 12, configured: false },
  }
  const config = await getChainConfig()
  assert.strictEqual(config.configured, false)
  assert.strictEqual(config.receiveAddress, '')
  assert.strictEqual(config.chainId, 11155111)
})

test('getChainConfig 映射提款可用性与禁用原因', async () => {
  configNextResponse = {
    status: 200,
    body: {
      chain_id: 11155111,
      network_name: 'Sepolia Testnet',
      receive_address: '0x52908400098527886E0F7030069857D2E4169EE7',
      native_asset: 'ETH',
      confirmations: 12,
      configured: true,
      withdrawal_enabled: false,
      withdrawal_disabled_reason: '后端提款私钥未配置，提款功能已关闭',
    },
  }
  const config = await getChainConfig()
  // 收款地址正确 → configured 仍为 true；提款状态单独表达。
  assert.strictEqual(config.configured, true)
  assert.strictEqual(config.withdrawalEnabled, false)
  assert.strictEqual(config.withdrawalDisabledReason, '后端提款私钥未配置，提款功能已关闭')
  assert.strictEqual(chainConfigUnavailableMessage(config), '')
})

test('getChainConfig 旧后端缺字段时默认视为提款未明确关闭', async () => {
  configNextResponse = {
    status: 200,
    body: { chain_id: 11155111, network_name: 'Sepolia Testnet', receive_address: '0x52908400098527886E0F7030069857D2E4169EE7', native_asset: 'ETH', confirmations: 12, configured: true },
  }
  const config = await getChainConfig()
  assert.strictEqual(config.withdrawalEnabled, true)
  assert.strictEqual(config.withdrawalDisabledReason, '')
})

test('withdrawalUnavailableMessage 只在提款关闭时给出原因', () => {
  assert.strictEqual(withdrawalUnavailableMessage({ withdrawalEnabled: true }), '')
  assert.strictEqual(
    withdrawalUnavailableMessage({ withdrawalEnabled: false, withdrawalDisabledReason: '原因X' }),
    '原因X',
  )
  assert.strictEqual(
    withdrawalUnavailableMessage({ withdrawalEnabled: false }),
    '提款功能暂未启用：后端提款私钥未配置或与收款地址不匹配。',
  )
  assert.strictEqual(withdrawalUnavailableMessage(null), '正在加载提款配置，请稍候。')
})

test('chainConfigUsable：全部条件满足时才为 true', () => {
  const base = {
    chainId: 11155111,
    receiveAddress: '0x52908400098527886E0F7030069857D2E4169EE7',
    confirmations: 12,
    configured: true,
  }
  assert.strictEqual(chainConfigUsable(base), true)
  assert.strictEqual(chainConfigUsable({ ...base, configured: false }), false)
  assert.strictEqual(chainConfigUsable({ ...base, receiveAddress: '' }), false)
  assert.strictEqual(chainConfigUsable({ ...base, chainId: 1 }), false)
  assert.strictEqual(chainConfigUsable(null), false)
  assert.strictEqual(chainConfigUsable(undefined), false)
})

test('chainConfigUnavailableMessage 提示优先级', () => {
  assert.strictEqual(chainConfigUnavailableMessage(null), '正在加载充值配置，请稍候。')
  assert.strictEqual(
    chainConfigUnavailableMessage({ configured: false }),
    '充值功能暂不可用：后端尚未正确配置 Sepolia 收款地址。'
  )
  assert.strictEqual(
    chainConfigUnavailableMessage({ configured: true, receiveAddress: '', chainId: 11155111 }),
    '充值地址未配置，充值功能暂不可用。'
  )
  assert.strictEqual(
    chainConfigUnavailableMessage({ configured: true, receiveAddress: '0xabc', chainId: 1 }),
    '后端链 ID 与前端不一致，充值功能暂不可用。'
  )
})
