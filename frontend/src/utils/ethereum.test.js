import { describe, test } from 'node:test'
import assert from 'node:assert'
import {
  isValidEVMAddress,
  sameAddress,
  normalizeChainId,
  isSepoliaChain,
  SEPOLIA_CHAIN_ID,
  SEPOLIA_CHAIN_NAME,
  WALLET_ERROR_CODE,
  describeWalletError,
  WalletError,
} from '../utils/ethereum.js'

describe('isValidEVMAddress', () => {
  test('接受正确地址，大小写不敏感', () => {
    assert.strictEqual(isValidEVMAddress('0x52908400098527886E0F7030069857D2E4169EE7'), true)
    assert.strictEqual(isValidEVMAddress('0x52908400098527886e0f7030069857d2e4169ee7'), true)
  })
  test('拒绝非法输入', () => {
    assert.strictEqual(isValidEVMAddress('0x123'), false)
    assert.strictEqual(isValidEVMAddress(''), false)
    assert.strictEqual(isValidEVMAddress(null), false)
    assert.strictEqual(isValidEVMAddress('0xZZZZ'), false)
  })
})

describe('sameAddress', () => {
  test('大小写不敏感相等', () => {
    assert.strictEqual(sameAddress('0x52908400098527886E0F7030069857D2E4169EE7', '0x52908400098527886e0f7030069857d2e4169ee7'), true)
  })
  test('非法地址不相等', () => {
    assert.strictEqual(sameAddress('0xabc', '0xdef'), false)
    assert.strictEqual(sameAddress('', ''), false)
  })
})

describe('normalizeChainId', () => {
  test('数字与十六进制均解析为 Sepolia', () => {
    assert.strictEqual(normalizeChainId(11155111), 11155111)
    assert.strictEqual(normalizeChainId('0xaa36a7'), 11155111)
    assert.strictEqual(normalizeChainId('11155111'), 11155111)
  })
  test('无效值返回 null', () => {
    assert.strictEqual(normalizeChainId(''), null)
    assert.strictEqual(normalizeChainId(null), null)
    assert.strictEqual(normalizeChainId('0xgggg'), null)
    assert.strictEqual(normalizeChainId(0), null)
  })
})

describe('isSepoliaChain', () => {
  test('仅识别 Sepolia chainId', () => {
    assert.strictEqual(isSepoliaChain(11155111), true)
    assert.strictEqual(isSepoliaChain('0xaa36a7'), true)
    assert.strictEqual(isSepoliaChain(1), false)
    assert.strictEqual(isSepoliaChain(null), false)
  })
})

describe('describeWalletError', () => {
  test('4001 归一化为用户取消', () => {
    const err = describeWalletError({ code: 4001 })
    assert.strictEqual(err.code, WALLET_ERROR_CODE.rejected)
    assert.ok(/取消/.test(err.message))
  })
  test('4902 归一化为未添加网络', () => {
    assert.strictEqual(describeWalletError({ code: 4902 }).code, WALLET_ERROR_CODE.wrongNetwork)
  })
  test('已是 WalletError 时原样返回', () => {
    const original = new WalletError('boom', { code: WALLET_ERROR_CODE.notInstalled })
    assert.strictEqual(describeWalletError(original), original)
  })
})

describe('网络常量', () => {
  test('Sepolia 常量与后端一致', () => {
    assert.strictEqual(SEPOLIA_CHAIN_ID, 11155111)
    assert.strictEqual(SEPOLIA_CHAIN_NAME, 'Sepolia Testnet')
  })
})
