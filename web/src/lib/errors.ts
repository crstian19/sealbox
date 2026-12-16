// The failures the create and the request forms share: reserving a record,
// uploading its files and completing it can fail the same three ways (§5, §9),
// and a 401 always means "sign in again, the draft stays".

import type { Key } from './i18n/en'
import { t } from './i18n.svelte'
import {
	Backend,
	CreateRestricted,
	Network,
	RateLimited,
	Unauthorized,
} from './sealbox'

/** rateLimitMessage says how long to wait in the unit a person uses: seconds
 * under a minute, minutes from a minute on, with singular and plural. */
export function rateLimitMessage(retryAfter: number): string {
	const seconds = Number.isFinite(retryAfter)
		? Math.max(0, Math.round(retryAfter))
		: 60
	if (seconds >= 60) {
		const minutes = Math.max(1, Math.round(seconds / 60))
		return minutes === 1
			? t('tooManyMinute')
			: t('tooManyMinutes', { n: minutes })
	}
	return t('tooMany', { s: seconds })
}

/** What the card shows after a failed create or complete. */
export interface Failure {
	/** Message to render in the card's alert. */
	message: string
	/** True when the session expired: the card offers Sign in and keeps the
	 * draft instead of the generic failure. */
	sessionExpired: boolean
}

/**
 * failure maps an API error to the card's message. fallback is the dictionary
 * key of the generic message for this flow, so a network error says what the
 * reader was doing.
 */
export function failure(err: unknown, fallback: Key): Failure {
	if (err instanceof Unauthorized) {
		return { message: t('sessionExpired'), sessionExpired: true }
	}
	if (err instanceof CreateRestricted) {
		return { message: t('createRestricted'), sessionExpired: false }
	}
	if (err instanceof Network) {
		return { message: t('networkDown'), sessionExpired: false }
	}
	if (err instanceof Backend) {
		return { message: t('backendDown'), sessionExpired: false }
	}
	if (err instanceof RateLimited) {
		return {
			message: rateLimitMessage(err.retryAfter),
			sessionExpired: false,
		}
	}
	return { message: t(fallback), sessionExpired: false }
}

/**
 * deleteFailure maps a failed burn: a rate limit says how long to wait,
 * an answer that never came cannot say whether the secret is gone, and
 * anything else is the generic "could not be deleted".
 */
export function deleteFailure(err: unknown): string {
	if (err instanceof RateLimited) return rateLimitMessage(err.retryAfter)
	const unanswered =
		err instanceof Network ||
		(err instanceof DOMException && err.name === 'TimeoutError')
	return unanswered ? t('deleteUnknown') : t('deleteFailed')
}
