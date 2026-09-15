/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import assert from 'node:assert/strict'

import { describe, test } from 'vitest'

import { getUpstreamUnitPricePerM } from '../lib/format'
import type { LogOtherData } from '../types'

function upstreamOther(overrides: Partial<LogOtherData>): LogOtherData {
  return {
    billing_price_source: 'litellm_upstream_cost',
    upstream_markup: 1.1,
    ...overrides,
  }
}

function assertClose(actual: number | undefined, expected: number) {
  assert.ok(actual != null, `expected ${expected}, got ${actual}`)
  assert.ok(
    Math.abs(actual - expected) < 1e-6,
    `expected ${expected}, got ${actual}`
  )
}

describe('getUpstreamUnitPricePerM', () => {
  test('converts per-token prices to per-million and applies the markup', () => {
    const price = getUpstreamUnitPricePerM(
      upstreamOther({
        upstream_input_price_usd: '0.0001',
        upstream_output_price_usd: '0.0003',
        upstream_cache_read_price_usd: '0.000000075',
      })
    )
    assert.ok(price)
    assertClose(price.input, 110)
    assertClose(price.output, 330)
    assertClose(price.cacheRead, 0.0825)
  })

  test('treats a missing markup as 1', () => {
    const price = getUpstreamUnitPricePerM(
      upstreamOther({
        upstream_markup: undefined,
        upstream_input_price_usd: '0.0001',
      })
    )
    assert.ok(price)
    assertClose(price.input, 100)
    assert.equal(price.output, undefined)
    assert.equal(price.cacheRead, undefined)
  })

  test('ignores rows that were not settled from the upstream cost', () => {
    assert.equal(
      getUpstreamUnitPricePerM(
        upstreamOther({
          billing_price_source: 'ratio_fallback',
          upstream_input_price_usd: '0.0001',
        })
      ),
      null
    )
    assert.equal(getUpstreamUnitPricePerM(null), null)
    assert.equal(getUpstreamUnitPricePerM({}), null)
  })

  test('requires an input price', () => {
    assert.equal(
      getUpstreamUnitPricePerM(
        upstreamOther({ upstream_output_price_usd: '0.0003' })
      ),
      null
    )
  })

  test('rejects malformed and negative prices', () => {
    for (const raw of ['abc', '-0.0001']) {
      assert.equal(
        getUpstreamUnitPricePerM(
          upstreamOther({ upstream_input_price_usd: raw })
        ),
        null,
        raw
      )
    }
  })
})
