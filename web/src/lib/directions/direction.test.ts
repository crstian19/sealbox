import fc from 'fast-check'
import { describe, expect, it } from 'vitest'
import { type Direction, parseDirection } from './direction.svelte.ts'

const NAMES: Direction[] = ['a', 'b', 'c']

describe('parseDirection', () => {
	it('reads the direction from the query string', () => {
		expect(parseDirection('?direction=a', true)).toBe('a')
		expect(parseDirection('?direction=b', true)).toBe('b')
		expect(parseDirection('?direction=c', true)).toBe('c')
	})

	it('accepts the name in any case and with company', () => {
		expect(parseDirection('?direction=B', true)).toBe('b')
		expect(parseDirection('?foo=1&direction=c&bar=2', true)).toBe('c')
		expect(parseDirection('?direction=%20a%20', true)).toBe('a')
	})

	it('falls back to the current look for anything else', () => {
		expect(parseDirection('', true)).toBe('')
		expect(parseDirection('?direction=', true)).toBe('')
		expect(parseDirection('?direction=d', true)).toBe('')
		expect(parseDirection('?direction=ab', true)).toBe('')
		expect(parseDirection('?other=a', true)).toBe('')
	})

	it('never answers in a production build', () => {
		expect(parseDirection('?direction=a', false)).toBe('')
		expect(parseDirection('?direction=b&x=1', false)).toBe('')
	})

	it('only ever answers a known direction or the current look', () => {
		fc.assert(
			fc.property(fc.string(), (search) => {
				const dev = parseDirection(search, true)
				return dev === '' || NAMES.includes(dev)
			}),
		)
		fc.assert(
			fc.property(
				fc.string(),
				(search) => parseDirection(search, false) === '',
			),
		)
	})

	it('a direction named in the query is the one returned', () => {
		fc.assert(
			fc.property(fc.constantFrom(...NAMES), (name) => {
				const search = `?q=${encodeURIComponent(name)}&direction=${name}`
				return parseDirection(search, true) === name
			}),
		)
	})
})
