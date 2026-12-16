// Sharing a link by email, without a server: the page builds a `mailto:` URL
// and the browser hands it to whatever mail client the reader already uses.
// Nothing is sent from here and the instance never learns where a link went.

/** The wording of the message, already in the reader's language. */
export interface EmailShare {
	subject: string
	intro: string
	note: string
	/** Extra line for a password-protected secret: the recipient has to ask
	 * for the password through another channel. */
	passwordNote?: string
}

/**
 * emailBody lays the message out: the intro line, the link alone on its own
 * line so no client wraps it, then the note and, when there is one, the line
 * about the password. A blank line between the parts keeps the link visually
 * apart in every client.
 */
export function emailBody(share: EmailShare, link: string): string {
	return [share.intro, link, share.note, share.passwordNote]
		.filter((part): part is string => Boolean(part))
		.join('\n\n')
}

/**
 * mailtoHref builds the URL. Every part is percent-encoded on its own: the
 * link carries `#` (the key fragment) and may carry `?`, `&` and `=`, and any
 * of them would otherwise end the mailto query or cut the message short.
 *
 * The key travels inside the body: that is what makes the message usable, and
 * why the page says the provider will see it.
 */
export function mailtoHref(share: EmailShare, link: string): string {
	const subject = encodeURIComponent(share.subject)
	const body = encodeURIComponent(emailBody(share, link))
	return `mailto:?subject=${subject}&body=${body}`
}
