import {
	type Browser,
	type BrowserContext,
	type BrowserContextOptions,
	test as base,
	expect,
} from '@playwright/test'

/**
 * Every test runs against a page that carries the enforcing CSP, so the
 * browser itself reports anything that breaks it: a string that reached an
 * injection sink (Trusted Types), a script the hashes do not cover, a network
 * call to a third party. These fixtures collect those reports and fail the
 * test that recorded one, so a new sink or a policy that drifted cannot pass
 * the suite silently.
 */

/** Violation is one securitypolicyviolation report, flattened for the message. */
export type Violation = {
	/** effectiveDirective: 'require-trusted-types-for' for a Trusted Types block. */
	directive: string
	/** disposition: 'enforce', or 'report' under a report-only header. */
	disposition: string
	/** blockedURI: the URL the policy stopped (empty for a sink). */
	blocked: string
	/** sample: the first bytes the browser copied from the blocked value. */
	sample: string
	/** sourceFile and line: where in the bundle the sink lives. */
	source: string
	line: number
}

/** NAME is the binding that carries a report from the page to this process. */
const NAME = '__cspViolation'

/** Csp watches the contexts a test opens itself, on top of the default one. */
export type Csp = {
	/** watch collects the violations of a context that is already open. */
	watch(context: BrowserContext): Promise<void>
	/** context opens a context like browser.newContext() and watches it. */
	context(
		browser: Browser | null | undefined,
		options?: BrowserContextOptions,
	): Promise<BrowserContext>
}

export const test = base.extend<{ csp: Csp }>({
	csp: async ({ browser }, use, testInfo) => {
		const reports: Violation[] = []

		// The listener starts before any page script and the report crosses to
		// this process, so a navigation cannot lose it.
		const watch = async (context: BrowserContext) => {
			await context.exposeFunction(NAME, (report: Violation) => {
				reports.push(report)
			})
			await context.addInitScript((binding: string) => {
				document.addEventListener('securitypolicyviolation', (event) => {
					const send = (
						window as unknown as Record<
							string,
							((report: unknown) => void) | undefined
						>
					)[binding]
					send?.({
						directive: event.effectiveDirective,
						disposition: event.disposition,
						blocked: event.blockedURI,
						sample: (event.sample ?? '').slice(0, 200),
						source: event.sourceFile ?? '',
						line: event.lineNumber ?? 0,
					})
				})
			}, NAME)
		}

		await use({
			watch,
			context: async (target, options) => {
				const context = await (target ?? browser).newContext(options)
				await watch(context)
				return context
			},
		})

		if (reports.length === 0) return
		if (testInfo.status !== testInfo.expectedStatus) {
			// The test already failed for its own reason: show the reports
			// without burying that failure under this one.
			console.log('CSP violations:', reports)
			return
		}
		expect(reports, 'the browser recorded CSP violations').toEqual([])
	},

	context: async ({ context, csp }, use) => {
		await csp.watch(context)
		await use(context)
	},
})

/** allowClipboard grants the clipboard permissions in the one browser that
 * has them. Firefox and WebKit reject the Chromium permission names as
 * unknown at context creation, and a local page already allows a real click
 * to write the clipboard there. */
export async function allowClipboard(
	context: BrowserContext,
	browserName: string,
): Promise<void> {
	if (browserName !== 'chromium') return
	await context.grantPermissions(['clipboard-read', 'clipboard-write'])
}

export { expect }
