import { describe, expect, it } from 'vitest'
import { deleteFailure } from './errors'
import { Backend, Network } from './sealbox'

describe('deleteFailure', () => {
	it('does not claim the secret is still there when no answer came', () => {
		for (const err of [
			new Network(),
			new DOMException('signal timed out', 'TimeoutError'),
		]) {
			expect(deleteFailure(err)).toContain('may be deleted already')
		}
	})

	it('says it was not deleted when the server refused', () => {
		expect(deleteFailure(new Backend())).toBe(
			'The secret could not be deleted. Try again in a moment.',
		)
	})
})
