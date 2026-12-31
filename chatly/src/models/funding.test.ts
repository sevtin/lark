// @vitest-environment happy-dom
import { describe, expect, it, beforeEach } from 'vitest'
import { cnyToCents, formatCny, readFundingRequest, saveFundingRequest } from './funding'

describe('funding integer amounts and original request identity', () => {
  beforeEach(() => sessionStorage.clear())
  it('converts cents without floating point or truncation', () => {
    expect(cnyToCents('0.01')).toBe('1')
    expect(cnyToCents('12.3')).toBe('1230')
    expect(cnyToCents('92233720368547758.07')).toBe('9223372036854775807')
    expect(formatCny('9223372036854775807')).toBe('92233720368547758.07')
    expect(formatCny('-1')).toBe('-0.01')
    for (const input of ['0', '01', '1.001', '-1', '1e2', ' 1', '92233720368547758.08'])
      expect(() => cnyToCents(input)).toThrow()
  })
  it('preserves one account original semantic parameters without credentials', () => {
    const request = {
      uid: '10',
      mode: 'transfer' as const,
      requestId: '00000000-0000-4000-8000-000000000001',
      amount: '1234',
      convId: '30',
      convType: 1,
      remark: 'test',
    }
    saveFundingRequest(request)
    expect(readFundingRequest('10')).toEqual(request)
    expect(readFundingRequest('20')).toBeNull()
    expect(sessionStorage.getItem('chatly.funding.request:10')).not.toContain('password')
    const other = { ...request, uid: '20', requestId: '00000000-0000-4000-8000-000000000002' }
    saveFundingRequest(other)
    expect(readFundingRequest('10')).toEqual(request)
    expect(readFundingRequest('20')).toEqual(other)
    saveFundingRequest(null)
    expect(readFundingRequest('20')).toBeNull()
    expect(readFundingRequest('10')).toEqual(request)
    saveFundingRequest(null, '10')
    expect(readFundingRequest('10')).toBeNull()
  })
  it('restores the explicit current group envelope parameters without changing them', () => {
    const request = {
      uid: '10',
      mode: 'envelope' as const,
      requestId: '00000000-0000-4000-8000-000000000003',
      convId: '30',
      convType: 2,
      amount: '300',
      envelopeType: 2,
      totalCount: 3,
      remark: '好运',
    }
    saveFundingRequest(request)
    expect(readFundingRequest('10')).toEqual(request)
  })
  it.each(['convType', 'envelopeType', 'totalCount'])(
    'does not infer a missing required %s field or modify the stored request',
    (field) => {
      const request: Record<string, unknown> = {
        uid: '10',
        mode: 'envelope',
        requestId: '00000000-0000-4000-8000-000000000003',
        convId: '30',
        convType: 2,
        amount: '300',
        envelopeType: 2,
        totalCount: 3,
        remark: '好运',
      }
      delete request[field]
      const stored = JSON.stringify(request)
      sessionStorage.setItem('chatly.funding.request:10', stored)
      expect(readFundingRequest('10')).toBeNull()
      expect(sessionStorage.getItem('chatly.funding.request:10')).toBe(stored)
    },
  )
})
