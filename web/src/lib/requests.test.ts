/**
 * Vitest tests for the request-a-secret glue (spec §4, §5): the TTL choices
 * follow the server's cap and the two links are built exactly as the spec
 * writes them. The suite 2 crypto itself is covered by crypto/suite2.test.ts.
 */

import { describe, expect, it } from 'vite-plus/test'

import { requestLinks, ttlChoices } from './requests'

const HOUR = 3600
const DAY = 24 * HOUR

// Fragments shaped like the ones suite 2 builds ("2.<b64u>"); their parsing
// is covered by crypto/suite2.test.ts. Only the URL shapes matter here.
const PUB_FRAG = '2.qry82kdrw8ts83kq.zys7jhe8dkw0q2n1'
const PRIV_FRAG = '2.m9zndye02k9s8e6k'
const ID = 'abcdefghijkmnopqrstuwx'

describe('ttlChoices', () => {
	it('offers the standard steps capped at the server max', () => {
		expect(ttlChoices(7 * DAY)).toEqual([HOUR, DAY, 7 * DAY])
		expect(ttlChoices(30 * DAY)).toEqual([HOUR, DAY, 7 * DAY, 30 * DAY])
	})

	it('adds the cap when it falls between two steps', () => {
		expect(ttlChoices(3 * DAY)).toEqual([HOUR, DAY, 3 * DAY])
		expect(ttlChoices(DAY + 1)).toEqual([HOUR, DAY, DAY + 1])
	})

	it('reduces to the cap alone when it is below the first step', () => {
		expect(ttlChoices(HOUR)).toEqual([HOUR])
		expect(ttlChoices(1800)).toEqual([1800])
		expect(ttlChoices(60)).toEqual([60])
	})
})

describe('requestLinks', () => {
	it('builds the two links of one request id', () => {
		const links = requestLinks('https://seal.example', ID, PUB_FRAG, PRIV_FRAG)
		expect(links.publicLink).toBe(`https://seal.example/r/${ID}#${PUB_FRAG}`)
		expect(links.privateLink).toBe(
			`https://seal.example/r/${ID}/open#${PRIV_FRAG}`,
		)
	})

	it('does not break when the host ends in a slash', () => {
		const links = requestLinks('https://seal.example/', ID, PUB_FRAG, PRIV_FRAG)
		expect(links.publicLink).toBe(`https://seal.example/r/${ID}#${PUB_FRAG}`)
		expect(links.privateLink).toBe(
			`https://seal.example/r/${ID}/open#${PRIV_FRAG}`,
		)
	})
})
