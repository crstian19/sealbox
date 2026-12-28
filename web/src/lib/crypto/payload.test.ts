import { describe, expect, it } from 'vite-plus/test'
import { marshal, unmarshal } from './payload'

describe('marshal', () => {
	// The same cases as TestMarshalPayloadEscapes in internal/suite1: the two
	// clients must write the same bytes, and markup must not grow past the
	// envelope limit of a text within the text limit (§9).
	it.each([
		['<a href="x">&</a>', '<a href=\\"x\\">&</a>'],
		['a\tb\nc\\', 'a\\tb\\nc\\\\'],
		['\u2028\u2029', '\\u2028\\u2029'],
		['\u001b[0m', '\\u001b[0m'],
	])('writes %j with the shortest escapes', (text, escaped) => {
		const bytes = marshal({ kind: 'text', text })
		expect(new TextDecoder().decode(bytes)).toBe(
			`{"kind":"text","text":"${escaped}"}`,
		)
		expect(unmarshal(bytes).text).toBe(text)
	})
})
