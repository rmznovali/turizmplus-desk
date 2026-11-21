import { describe, test, expect } from 'vitest'
import { createFormSchema } from './instagramSettingsSchema'

const mockT = (key, params) => `${key} ${JSON.stringify(params || {})}`
const schema = createFormSchema(mockT)

const valid = { app_id: '1234567890', app_secret: '', webhook_verify_token: 'a'.repeat(32) }

describe('Instagram settings schema', () => {
  test('valid', () => expect(() => schema.parse(valid)).not.toThrow())
  test('app id with spaces around it', () =>
    expect(schema.parse({ ...valid, app_id: ' 123 ' }).app_id).toBe('123'))
  test('app id digits only', () => expect(() => schema.parse({ ...valid, app_id: 'abc' })).toThrow())
  test('short verify token', () =>
    expect(() => schema.parse({ ...valid, webhook_verify_token: 'short' })).toThrow())
  test('masked token kept', () =>
    expect(() => schema.parse({ ...valid, webhook_verify_token: '••••••••••' })).not.toThrow())
  test('empty token allowed', () =>
    expect(() => schema.parse({ ...valid, webhook_verify_token: '' })).not.toThrow())
})
