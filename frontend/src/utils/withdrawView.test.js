import { describe, test } from 'node:test'
import assert from 'node:assert'
import { parseETHAmount } from './ethAmount.js'
import {
  canUseMaxAvailable,
  formatETHAmount,
  isSameAddress,
  isWalletBoundToAccount,
  maxAvailableAmount,
  parseETHUnits,
  resolveBalanceValues,
  resolveHistoryState,
  resolveWalletBindingState,
  resolveWithdrawalSubmitError,
  selectWithdrawalTarget,
  validateWithdrawalAmount,
} from './withdrawView.js'

describe('formatETHAmount（余额展示）', () => {
  test('8 位精度十进制字符串原样展示', () => {
    assert.strictEqual(formatETHAmount('0.01000000'), '0.01000000')
  })
  test('空值展示占位符', () => {
    assert.strictEqual(formatETHAmount(null), '—')
    assert.strictEqual(formatETHAmount(undefined), '—')
    assert.strictEqual(formatETHAmount(''), '—')
  })
})

describe('parseETHUnits（内部单位解析，不直接对小数字符串用 BigInt）', () => {
  test('可用余额字符串转换为内部单位', () => {
    assert.strictEqual(parseETHUnits('0.01000000').toString(), '1000000')
    assert.strictEqual(parseETHUnits('1').toString(), '100000000')
  })
  test('零或空视为 0，不抛出 SyntaxError', () => {
    assert.strictEqual(parseETHUnits('0.00000000').toString(), '0')
    assert.strictEqual(parseETHUnits(null).toString(), '0')
    assert.strictEqual(parseETHUnits('').toString(), '0')
  })
})

describe('canUseMaxAvailable（“最大可用”按钮可用性）', () => {
  test('余额加载中时禁用', () => {
    assert.strictEqual(canUseMaxAvailable({ balanceLoading: true, balanceError: null, available: '1.00000000' }), false)
  })
  test('余额加载失败时禁用', () => {
    assert.strictEqual(canUseMaxAvailable({ balanceLoading: false, balanceError: '网络错误', available: '1.00000000' }), false)
  })
  test('可用余额为 0 时禁用', () => {
    assert.strictEqual(canUseMaxAvailable({ balanceLoading: false, balanceError: null, available: '0.00000000' }), false)
    assert.strictEqual(canUseMaxAvailable({ balanceLoading: false, balanceError: null, available: null }), false)
  })
  test('可用余额大于 0 时启用', () => {
    assert.strictEqual(canUseMaxAvailable({ balanceLoading: false, balanceError: null, available: '0.01000000' }), true)
  })
})

describe('maxAvailableAmount（点击最大可用填充金额）', () => {
  test('仅填入可用余额，不含冻结余额', () => {
    assert.strictEqual(maxAvailableAmount('0.05000000'), '0.05000000')
    assert.strictEqual(maxAvailableAmount(null), '0.00000000')
  })
  test('结果为 8 位十进制字符串，可直接提交校验', () => {
    const amount = maxAvailableAmount('0.12345678')
    assert.strictEqual(amount, '0.12345678')
  })
})

describe('resolveBalanceValues（资金卡片）', () => {
  test('未加载时三项均显示占位符', () => {
    const v = resolveBalanceValues({ available: null, frozen: null, total: null, balanceLoading: true, balanceError: null })
    assert.strictEqual(v.available, '—')
    assert.strictEqual(v.frozen, '—')
    assert.strictEqual(v.total, '—')
  })
  test('加载失败时三项均显示占位符', () => {
    const v = resolveBalanceValues({ available: '1.00000000', frozen: '0', total: '1.00000000', balanceLoading: false, balanceError: '失败' })
    assert.strictEqual(v.available, '—')
    assert.strictEqual(v.frozen, '—')
    assert.strictEqual(v.total, '—')
  })
  test('就绪时展示可用、冻结、总额', () => {
    const v = resolveBalanceValues({ available: '0.01000000', frozen: '0.02000000', total: '0.03000000', balanceLoading: false, balanceError: null })
    assert.strictEqual(v.available, '0.01000000')
    assert.strictEqual(v.frozen, '0.02000000')
    assert.strictEqual(v.total, '0.03000000')
  })
})

describe('resolveHistoryState（提款历史状态机）', () => {
  test('正在加载', () => {
    assert.strictEqual(resolveHistoryState({ historyLoading: true, historyError: null, items: [] }), 'loading')
  })
  test('加载失败', () => {
    assert.strictEqual(resolveHistoryState({ historyLoading: false, historyError: '网络错误', items: [] }), 'error')
  })
  test('无记录', () => {
    assert.strictEqual(resolveHistoryState({ historyLoading: false, historyError: null, items: [] }), 'empty')
  })
  test('有记录', () => {
    assert.strictEqual(resolveHistoryState({ historyLoading: false, historyError: null, items: [{ withdrawal_id: 'x' }] }), 'ready')
  })
})

describe('resolveWalletBindingState（钱包绑定展示）', () => {
  test('加载中', () => {
    const s = resolveWalletBindingState({ boundAddress: '', metamaskAddress: '', walletLoading: true })
    assert.strictEqual(s.kind, 'loading')
    assert.strictEqual(s.text, '正在读取已绑定钱包…')
  })
  test('后端未绑定任何钱包', () => {
    const s = resolveWalletBindingState({ boundAddress: '', metamaskAddress: '0xabc', walletLoading: false })
    assert.strictEqual(s.kind, 'none')
    assert.strictEqual(s.text, '当前账户尚未绑定 Sepolia 钱包，请先在充值页完成签名绑定')
  })
  test('后端已绑定，MetaMask 未连接：仍显示绑定地址，不显示未绑定', () => {
    const s = resolveWalletBindingState({ boundAddress: '0xDEADBEEF', metamaskAddress: '', walletLoading: false })
    assert.strictEqual(s.kind, 'unconnected')
    assert.strictEqual(s.displayAddress, '0xDEADBEEF')
  })
  test('后端已绑定，MetaMask 连接其他地址：只提示差异，不视为错误', () => {
    const s = resolveWalletBindingState({ boundAddress: '0xDEADBEEF', metamaskAddress: '0xCAFEBABE', walletLoading: false })
    assert.strictEqual(s.kind, 'notice')
    assert.strictEqual(s.displayAddress, '0xDEADBEEF')
    assert.ok(!s.text.includes('不一致'), '不得再出现「不一致」这类错误文案')
  })
  test('后端已绑定且 MetaMask 地址一致', () => {
    const s = resolveWalletBindingState({ boundAddress: '0xDEADBEEF', metamaskAddress: '0xdeadbeef', walletLoading: false })
    assert.strictEqual(s.kind, 'ok')
    assert.strictEqual(s.displayAddress, '0xDEADBEEF')
  })
})

describe('selectWithdrawalTarget（提款目标选择）', () => {
  const PLATFORM = '0xE80A1a15D1E644Ed87f5AE59a01b96940C703D43'
  const USER = '0xC062A7AEA388d26c9FEA04440418E55818B278F3'

  test('跳过平台固定钱包，选择第一条用户钱包', () => {
    const wallets = [
      { id: 1, address: PLATFORM, chain_id: 11155111 },
      { id: 2, address: USER, chain_id: 11155111 },
    ]
    assert.strictEqual(
      selectWithdrawalTarget(wallets, { chainId: 11155111, platformAddress: PLATFORM }),
      USER,
    )
  })
  test('全部都是平台钱包时返回空（前端拒绝提交）', () => {
    const wallets = [{ id: 1, address: PLATFORM.toLowerCase(), chain_id: 11155111 }]
    assert.strictEqual(selectWithdrawalTarget(wallets, { chainId: 11155111, platformAddress: PLATFORM }), '')
  })
  test('忽略非 Sepolia 绑定', () => {
    const wallets = [{ id: 1, address: USER, chain_id: 1 }]
    assert.strictEqual(selectWithdrawalTarget(wallets, { chainId: 11155111, platformAddress: PLATFORM }), '')
  })
  test('地址大小写不同仍能识别为平台钱包', () => {
    const wallets = [{ id: 1, address: PLATFORM.toUpperCase().replace('0X', '0x'), chain_id: 11155111 }]
    assert.strictEqual(selectWithdrawalTarget(wallets, { chainId: 11155111, platformAddress: PLATFORM }), '')
  })
  test('无绑定钱包时返回空', () => {
    assert.strictEqual(selectWithdrawalTarget([], { chainId: 11155111, platformAddress: PLATFORM }), '')
    assert.strictEqual(selectWithdrawalTarget(null, { chainId: 11155111, platformAddress: PLATFORM }), '')
  })
})

describe('isWalletBoundToAccount（充值页绑定判断）', () => {
  const PLATFORM = '0xE80A1a15D1E644Ed87f5AE59a01b96940C703D43'
  const USER = '0xC062A7AEA388d26c9FEA04440418E55818B278F3'

  test('用户钱包在绑定列表中返回 true', () => {
    const wallets = [{ id: 1, address: USER, chain_id: 11155111 }]
    assert.strictEqual(
      isWalletBoundToAccount(wallets, { address: USER.toLowerCase(), chainId: 11155111, platformAddress: PLATFORM }),
      true,
    )
  })
  test('平台钱包即使被错误绑定也不算有效绑定（排除假阳性）', () => {
    const wallets = [{ id: 2, address: PLATFORM, chain_id: 11155111 }]
    assert.strictEqual(
      isWalletBoundToAccount(wallets, { address: PLATFORM, chainId: 11155111, platformAddress: PLATFORM }),
      false,
    )
  })
  test('未连接钱包时返回 false', () => {
    assert.strictEqual(
      isWalletBoundToAccount([], { address: '', chainId: 11155111, platformAddress: PLATFORM }),
      false,
    )
  })
})

describe('resolveWithdrawalSubmitError（提款提交门禁）', () => {
  const BOUND = '0xC062A7AEA388d26c9FEA04440418E55818B278F3'
  const PLATFORM = '0xE80A1a15D1E644Ed87f5AE59a01b96940C703D43'
  const AVAILABLE_02_BIGINT = 20000000n // 0.2 ETH 的内部单位（1e8）

  test('可用余额 0.2 ETH 时输入 0.1 ETH 允许提交（BigInt 可用余额不得被当成 0）', () => {
    assert.strictEqual(
      resolveWithdrawalSubmitError({
        configured: true,
        boundAddress: BOUND,
        units: 10000000n,
        availableUnits: AVAILABLE_02_BIGINT,
      }),
      '',
    )
  })

  test('可用余额 0.2 ETH 时输入 0.2 ETH 允许提交（恰好等于可用余额）', () => {
    assert.strictEqual(
      resolveWithdrawalSubmitError({
        configured: true,
        boundAddress: BOUND,
        units: 20000000n,
        availableUnits: AVAILABLE_02_BIGINT,
      }),
      '',
    )
  })

  test('可用余额 0.2 ETH 时输入 0.20000001 ETH 拒绝', () => {
    assert.strictEqual(
      resolveWithdrawalSubmitError({
        configured: true,
        boundAddress: BOUND,
        units: 20000001n,
        availableUnits: AVAILABLE_02_BIGINT,
      }),
      '可用余额不足',
    )
  })

  test('十进制字符串形式的可用余额同样生效（1e8 精度）', () => {
    assert.strictEqual(
      resolveWithdrawalSubmitError({
        configured: true,
        boundAddress: BOUND,
        units: 10000000n,
        availableUnits: '0.20000000',
      }),
      '',
    )
    assert.strictEqual(
      resolveWithdrawalSubmitError({
        configured: true,
        boundAddress: BOUND,
        units: 30000000n,
        availableUnits: '0.20000000',
      }),
      '可用余额不足',
    )
  })

  test('MetaMask 连接平台钱包 Account 1、提款目标为 Account 2 时仍允许提交', () => {
    // MetaMask 地址与提款目标不同，只影响展示；提交门禁只看绑定与余额。
    const binding = resolveWalletBindingState({
      boundAddress: BOUND,
      metamaskAddress: PLATFORM,
      walletLoading: false,
    })
    assert.strictEqual(binding.kind, 'notice')
    assert.strictEqual(
      resolveWithdrawalSubmitError({
        configured: true,
        boundAddress: BOUND,
        units: 10000000n,
        availableUnits: AVAILABLE_02_BIGINT,
      }),
      '',
    )
  })

  test('没有有效绑定钱包时拒绝提交', () => {
    const message = resolveWithdrawalSubmitError({
      configured: true,
      boundAddress: '',
      units: 1000000n,
      availableUnits: AVAILABLE_02_BIGINT,
    })
    assert.ok(message.includes('尚未绑定'), message)
  })

  test('禁用配置或余额不足时仍然拒绝', () => {
    assert.ok(resolveWithdrawalSubmitError({
      configured: false, boundAddress: BOUND, units: 1n, availableUnits: AVAILABLE_02_BIGINT,
    }).length > 0)
    assert.strictEqual(resolveWithdrawalSubmitError({
      configured: true, boundAddress: BOUND, units: 1000000n, availableUnits: 0n,
    }), '可用余额不足')
  })
})

describe('validateWithdrawalAmount（提款金额校验）', () => {
  test('空金额提示「请输入提款金额」', () => {
    assert.strictEqual(validateWithdrawalAmount(''), '请输入提款金额')
    assert.strictEqual(validateWithdrawalAmount('   '), '请输入提款金额')
    assert.strictEqual(validateWithdrawalAmount(undefined), '请输入提款金额')
  })
  test('0.1 与 0.2 合法', () => {
    assert.strictEqual(validateWithdrawalAmount('0.1'), '')
    assert.strictEqual(validateWithdrawalAmount('0.2'), '')
    assert.strictEqual(validateWithdrawalAmount('0.00000001'), '')
  })
  test('超过 8 位小数被拒绝且不四舍五入', () => {
    assert.ok(validateWithdrawalAmount('0.123456789').includes('8 位小数'))
    assert.ok(validateWithdrawalAmount('0.000000001').includes('8 位小数'))
  })
  test('0 与非数字被拒绝', () => {
    assert.strictEqual(validateWithdrawalAmount('0'), '提款金额必须大于 0')
    assert.strictEqual(validateWithdrawalAmount('abc'), '金额格式非法')
    assert.strictEqual(validateWithdrawalAmount('-1'), '金额必须为正数')
    assert.ok(validateWithdrawalAmount('1e-8').length > 0)
  })
})

describe('提款服务状态与收款地址状态必须分开', () => {
  const BOUND = '0xC062A7AEA388d26c9FEA04440418E55818B278F3'

  test('收款地址已配置但提款服务关闭时，展示私钥类原因而不是「地址未配置」', () => {
    const message = resolveWithdrawalSubmitError({
      configured: true,
      withdrawalEnabled: false,
      withdrawalDisabledReason: '后端提款私钥未配置，提款功能已关闭',
      boundAddress: BOUND,
      units: 1000000n,
      availableUnits: 20000000n,
    })
    assert.strictEqual(message, '后端提款私钥未配置，提款功能已关闭')
    assert.ok(!message.includes('收款地址'))
  })

  test('提款服务关闭但没有原因时给出通用兜底文案', () => {
    const message = resolveWithdrawalSubmitError({
      configured: true,
      withdrawalEnabled: false,
      boundAddress: BOUND,
      units: 1000000n,
      availableUnits: 20000000n,
    })
    assert.ok(message.includes('提款功能暂未启用'), message)
  })

  test('收款地址缺失优先提示地址问题', () => {
    const message = resolveWithdrawalSubmitError({
      configured: false,
      withdrawalEnabled: false,
      withdrawalDisabledReason: '后端提款私钥未配置，提款功能已关闭',
      boundAddress: BOUND,
      units: 1000000n,
      availableUnits: 20000000n,
    })
    assert.ok(message.includes('收款地址'), message)
  })

  test('提款服务启用且余额充足时允许提交', () => {
    assert.strictEqual(
      resolveWithdrawalSubmitError({
        configured: true,
        withdrawalEnabled: true,
        boundAddress: BOUND,
        units: 10000000n,
        availableUnits: 20000000n,
      }),
      '',
    )
  })
})

describe('ETH / 内部单位精度换算', () => {
  test('0.1 ETH = 10000000 内部单位 = 1e17 wei', () => {
    const parsed = parseETHAmount('0.1')
    assert.strictEqual(parsed.units, 10000000n)
    assert.strictEqual(parsed.wei, 100000000000000000n)
    assert.strictEqual(parsed.weiHex, '0x16345785d8a0000')
  })
  test('0.2 ETH 严格大于 0.1 ETH（内部单位比较）', () => {
    assert.ok(parseETHAmount('0.2').units > parseETHAmount('0.1').units)
    assert.strictEqual(parseETHAmount('0.2').units, 20000000n)
  })
  test('最小精度 1e-8 ETH = 1 内部单位 = 1e10 wei', () => {
    const parsed = parseETHAmount('0.00000001')
    assert.strictEqual(parsed.units, 1n)
    assert.strictEqual(parsed.wei, 10000000000n)
  })
})
