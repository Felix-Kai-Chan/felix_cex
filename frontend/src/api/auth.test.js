import { describe, test } from 'node:test'
import assert from 'node:assert'
import { validateRegistration, registrationErrorMessage } from '../api/auth.js'

describe('validateRegistration', () => {
  test('合法输入通过', () => {
    assert.strictEqual(validateRegistration({ username: 'alice_01', password: 'Abcdefghij1!', confirmPassword: 'Abcdefghij1!' }), '')
  })
  test('用户名非法拒绝', () => {
    assert.ok(validateRegistration({ username: 'ab', password: 'Abcdefghij1!', confirmPassword: 'Abcdefghij1!' }).includes('用户名'))
    assert.ok(validateRegistration({ username: 'Alice!Name', password: 'Abcdefghij1!', confirmPassword: 'Abcdefghij1!' }).includes('用户名'))
  })
  test('密码太短或太长拒绝', () => {
    assert.ok(validateRegistration({ username: 'alice01', password: 'short1!', confirmPassword: 'short1!' }).includes('密码'))
    assert.strictEqual(validateRegistration({ username: 'alice01', password: 'x'.repeat(73), confirmPassword: 'x'.repeat(73) }), '密码长度必须在 10 到 72 字节之间')
  })
  test('两次密码不一致拒绝', () => {
    assert.ok(validateRegistration({ username: 'alice01', password: 'Abcdefghij1!', confirmPassword: 'Abcdefghij1?' }).includes('不一致'))
  })
})

describe('registrationErrorMessage', () => {
  test('409 报告用户名已占用', () => {
    assert.strictEqual(registrationErrorMessage({ status: 409, message: 'used' }), '用户名已被占用')
  })
  test('未知错误保留原始消息', () => {
    assert.strictEqual(registrationErrorMessage({ message: '网络错误' }), '网络错误')
  })
})
