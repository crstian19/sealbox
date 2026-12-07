<script lang="ts">
import { onMount } from 'svelte'
import { decode, unmarshal } from '#lib/crypto/index.ts'
import Icon from '#lib/Icon.svelte'
import { t } from '#lib/i18n.svelte.ts'
import { readResponse } from '#lib/requests.ts'
import { NotFound, RateLimited, takeFragment } from '#lib/sealbox.ts'
import { page } from '$app/state'

type Phase =
	| 'checking'
	| 'ready'
	| 'ratelimited'
	| 'revealing'
	| 'revealed'
	| 'gone'
	| 'broken'

const id = page.params.id ?? ''

let phase = $state<Phase>('checking')
// The request master M stays in memory only and is the only way to
// decrypt the answer (§4.2). Nothing is fetched before the reveal click,
// so a link preview cannot burn the answer.
let m: Uint8Array | null = null
let answer = $state('')
let busy = $state(false)
let error = $state('')
let copied = $state(false)

onMount(() => {
	// Opening the same link again in this tab only changes the fragment,
	// which does not reload the page: start over so it is read again.
	const restart = () => location.reload()
	window.addEventListener('hashchange', restart)
	readLink()
})

/** readLink parses the fragment strictly (the URL then loses it, §3.2).
 * On failure the private-link card explains that only the exact link
 * kept at creation can open the answer. */
async function readLink() {
	phase = 'checking'
	try {
		// Lazy import: the HPKE library stays out of the share pages.
		const s2 = await import('#lib/crypto/suite2.ts')
		const fragment = takeFragment()
		try {
			m = s2.parsePrivateFragment(fragment)
		} catch {
			phase = 'broken'
			return
		}
		phase = 'ready'
	} catch {
		phase = 'broken'
	}
}

async function attemptReveal() {
	if (busy || !m) return
	busy = true
	error = ''
	phase = 'revealing'
	try {
		const s2 = await import('#lib/crypto/suite2.ts')
		const keys = await s2.deriveKeys(m, decode(id))
		let envelope: Uint8Array
		try {
			envelope = await readResponse(id, keys.readToken)
		} catch (err) {
			if (err instanceof RateLimited) {
				error = t('tooMany', { s: err.retryAfter })
				phase = 'ratelimited'
				return
			}
			// Unknown id, not answered yet, already opened or expired all
			// look the same (§5).
			if (err instanceof NotFound) {
				phase = 'gone'
				return
			}
			throw err
		}
		const payload = unmarshal(await s2.open(m, decode(id), envelope))
		answer = payload.text ?? ''
		phase = 'revealed'
	} catch {
		// open() fails on every tampered or wrong-key input without
		// releasing plaintext (§4.3): only the exact link can decrypt.
		phase = 'broken'
	} finally {
		busy = false
	}
}

async function reveal(e: SubmitEvent) {
	e.preventDefault()
	attemptReveal()
}

async function copyAnswer() {
	try {
		await navigator.clipboard.writeText(answer)
		copied = true
		setTimeout(() => (copied = false), 1800)
	} catch {
		const el = document.getElementById('answer-text')
		if (el) window.getSelection()?.selectAllChildren(el)
	}
}
</script>

<svelte:head><meta name="robots" content="noindex" /></svelte:head>

{#if phase === 'checking'}
	<section class="card status appear" aria-live="polite">
		<span class="spinner" aria-hidden="true"></span>{t('checking')}
	</section>
{:else if phase === 'ready' || phase === 'revealing'}
	<form class="card stack appear" onsubmit={reveal} aria-labelledby="open-title" novalidate>
		<div>
			<h1 id="open-title">{t('openTitle')}</h1>
			<p class="lead">{t('openLead')}</p>
		</div>
		{#if error}<p class="error" role="alert"><Icon name="alert" />{error}</p>{/if}
		<button class="btn btn-primary btn-block" type="submit" disabled={phase === 'revealing'} aria-busy={phase === 'revealing'}>
			{#if phase === 'revealing'}<span class="spinner" aria-hidden="true"></span>{t('revealing')}{:else}<Icon name="eye" />{t('openButton')}{/if}
		</button>
	</form>
{:else if phase === 'ratelimited'}
	<section class="card stack appear" aria-labelledby="open-rl-title">
		<div>
			<h1 id="open-rl-title">{t('openTitle')}</h1>
		</div>
		{#if error}<p class="error" role="alert"><Icon name="alert" />{error}</p>{/if}
		<button class="btn btn-primary btn-block" type="button" onclick={attemptReveal}>
			<Icon name="refresh" />{t('tryAgain')}
		</button>
	</section>
{:else if phase === 'revealed'}
	<section class="card stack appear" aria-labelledby="answer-title">
		<h1 id="answer-title">{t('answerTitle')}</h1>
		<pre id="answer-text" class="answer mono unveil">{answer}</pre>
		<button class="btn btn-primary" type="button" onclick={copyAnswer}>
			<Icon name={copied ? 'check' : 'copy'} />{copied ? t('copied') : t('copyAnswer')}
		</button>
	</section>
{:else if phase === 'gone'}
	<section class="card stack appear" aria-labelledby="open-gone-title">
		<div>
			<h1 id="open-gone-title">{t('openGoneTitle')}</h1>
			<p class="lead">{t('openGoneLead')}</p>
		</div>
	</section>
{:else}
	<section class="card stack appear" aria-labelledby="broken-title">
		<div>
			<h1 id="broken-title">{t('brokenTitle')}</h1>
			<p class="lead">{t('brokenLead')}</p>
		</div>
	</section>
{/if}

<style>
	.status {
		display: flex;
		align-items: center;
		gap: 10px;
		color: var(--text-muted);
	}
	/* The answer wipes in from the left once, then is plain selectable text. */
	.unveil {
		animation: unveil 0.5s cubic-bezier(0.16, 1, 0.3, 1);
	}
	@keyframes unveil {
		from {
			clip-path: inset(0 100% 0 0);
			filter: blur(3px);
		}
	}
	.answer {
		margin: 0;
		padding: 16px;
		border: 1px solid var(--border);
		border-radius: var(--radius-sm);
		background: var(--surface-sunken);
		white-space: pre-wrap;
		overflow-wrap: anywhere;
		max-height: 50vh;
		overflow: auto;
		user-select: all;
	}
</style>
