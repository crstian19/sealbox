<script lang="ts">
	// File attachment control for the create page (spec §9 limits, §3.4 manifest).
	// Drop zone + file picker, a list with remove buttons, and limit validation
	// before any upload. Everything here is keyboard reachable (WCAG 2.2 AA).

	import { tick } from 'svelte'
	import {
		checkLimits,
		formatBytes,
		type PickedFile,
		planFiles,
		sanitiseFileName,
	} from '#lib/files.ts'
	import Icon from '#lib/Icon.svelte'
	import { t } from '#lib/i18n.svelte.ts'
	import type { Limits } from '#lib/sealbox.ts'

	let {
		limits,
		files = $bindable([] as PickedFile[]),
		locked = false,
		onedit,
	}: {
		limits: Limits
		files?: PickedFile[]
		/** True while the files are being sent: the list cannot change. */
		locked?: boolean
		/** Runs after the list changes, so the form can clear an old error. */
		onedit?: () => void
	} = $props()

	let violation = $derived(checkLimits(files, limits))

	/** tooBig names the refused file and the limit it is over. */
	const tooBig = (name: string) =>
		t('fileTooBig', {
			name: sanitiseFileName(name),
			size: formatBytes(limits.max_file_bytes),
		})

	function limitMessage(
		e: NonNullable<ReturnType<typeof checkLimits>>,
	): string {
		switch (e.kind) {
			case 'too_many':
				return t('fileTooMany', { count: limits.max_files })
			case 'too_big':
				return tooBig(e.name)
			case 'total_too_big':
				return t('totalTooBig')
		}
	}

	let input: HTMLInputElement | undefined = $state()
	let root = $state<HTMLDivElement>()
	let drop = $state<HTMLDivElement>()
	let dragOver = $state(false)
	// A picked file over the per-file limit is refused here, before the planner
	// runs: blobSize cannot hold sizes above the crypto ceiling, and a throw in
	// this handler would drop the file with no message.
	let refused = $state<string[]>([])
	const countLabel = $derived(
		files.length === 0
			? t('attachCountZero')
			: files.length === 1
				? t('attachCountOne')
				: t('attachCountMany', { n: files.length }),
	)

	function onPick(e: Event) {
		const input = e.currentTarget as HTMLInputElement
		const picked = input.files
		if (!picked) return
		addFiles(Array.from(picked))
		// Reset so picking the same file again still fires change.
		input.value = ''
	}

	function addFiles(picked: File[]) {
		if (picked.length === 0) return
		const ok = picked.filter((f) => f.size <= limits.max_file_bytes)
		refused = picked
			.filter((f) => f.size > limits.max_file_bytes)
			.map((f) => f.name)
		if (ok.length === 0) return
		files = [...files, ...planFiles(ok)]
		onedit?.()
	}

	function onDrop(e: DragEvent) {
		e.preventDefault()
		dragOver = false
		const dropped = e.dataTransfer?.files
		if (!dropped) return
		addFiles(Array.from(dropped))
	}

	async function remove(index: number) {
		files = files.filter((_, i) => i !== index)
		onedit?.()
		await tick()
		// The removed row and its key are gone: keep focus in the list, and on
		// the drop zone once the last file is removed (WCAG 2.4.3).
		const removes = root?.querySelectorAll<HTMLButtonElement>('.remove')
		const next = removes?.[Math.min(index, (removes?.length ?? 0) - 1)] ?? drop
		next?.focus()
	}
</script>

<!-- Files off (max_files = 0): no control and no hint. -->
{#if limits.max_files > 0}
	<div class="attach lockable" inert={locked} bind:this={root}>
		<!-- The group label is plain text: the file input is not a control of its
	     own (it is hidden and never focused), so a <label for> would announce
	     a second, focusable "Attach files" button (WCAG 2.4.7, 4.1.2). -->
		<span class="field-label" id="attach-label">{t('attachLabel')}</span>

		<!-- Drop zone: also a button, so keyboard users can open the picker. -->
		<div
			class="drop {dragOver ? 'over' : ''}"
			role="button"
			tabindex="0"
			bind:this={drop}
			aria-label={t('attachButton')}
			aria-describedby={`attach-hint${violation ? ' attach-violation' : ''}${refused.length > 0 ? ' attach-refused' : ''}`}
			ondragover={(e) => {
				e.preventDefault()
				dragOver = true
			}}
			ondragleave={() => {
				dragOver = false
			}}
			ondrop={onDrop}
			onkeydown={(e) => {
				if (e.key === 'Enter' || e.key === ' ') {
					e.preventDefault()
					input?.click()
				}
			}}
			onclick={() => input?.click()}
		>
			<Icon name="paperclip" size={18} />
			<span>{dragOver ? t('attachDrop') : t('attachButton')}</span>
		</div>

		<!-- The picker input is hidden outright: it opens through the drop zone's
	     click() and stays out of the tab order and the accessibility tree. -->
		<input
			bind:this={input}
			id="attach-input"
			type="file"
			multiple
			hidden
			onchange={onPick}
		/>

		<p class="hint" id="attach-hint">
			{t('attachHint', {
				count: limits.max_files,
				maxSize: formatBytes(limits.max_file_bytes),
				maxTotal: formatBytes(limits.max_upload_bytes),
			})}
		</p>

		{#if files.length > 0}
			<ul class="filelist">
				{#each files as f, i (f.fileId)}
					<li class="file">
						<span class="fname">{sanitiseFileName(f.file.name)}</span>
						<span class="fsize tabular">{formatBytes(f.file.size)}</span>
						<!-- aurora has no icon-only key; this stays a plain button
						(see the report in the PR). -->
						<button
							type="button"
							class="remove"
							aria-label={t('attachRemove', {
								name: sanitiseFileName(f.file.name),
							})}
							onclick={() => remove(i)}
						>
							<Icon name="trash" size={14} />
						</button>
					</li>
				{/each}
			</ul>
		{/if}

		<p class="sr-only" role="status">{countLabel}</p>

		{#if violation}
			<p
				class="alert alert-error alert-soft"
				role="alert"
				id="attach-violation"
			>
				<Icon name="alert" />{limitMessage(violation)}
			</p>
		{/if}
		{#if refused.length > 0}
			<div
				class="alert alert-error alert-soft"
				role="alert"
				id="attach-refused"
			>
				<Icon name="alert" />
				<div class="refused">
					{#each refused as name, i (i)}<p>{tooBig(name)}</p>{/each}
				</div>
			</div>
		{/if}
	</div>
{/if}

<style>
	.attach {
		display: grid;
		/* A track may shrink below its content, so a long file name is cut with
		 * an ellipsis instead of widening the card. */
		grid-template-columns: minmax(0, 1fr);
		gap: var(--space-3);
	}
	.drop {
		display: flex;
		align-items: center;
		justify-content: center;
		gap: var(--space-2);
		min-height: 2.75rem;
		padding: var(--space-4);
		border: 1.5px dashed var(--control-border);
		border-radius: var(--radius-sm);
		color: var(--text-muted);
		cursor: pointer;
		transition:
			border-color 0.15s ease,
			background-color 0.15s ease;
		font-size: var(--text-body);
		font-weight: 500;
	}
	.drop:hover,
	.drop.over {
		border-color: var(--brand);
		background: var(--brand-soft);
	}
	.drop:focus-visible {
		outline: 2px solid var(--brand);
		outline-offset: 2px;
	}
	.filelist {
		display: grid;
		grid-template-columns: minmax(0, 1fr);
		gap: var(--space-2);
		margin: 0;
		padding: 0;
		list-style: none;
	}
	.file {
		display: flex;
		align-items: center;
		gap: var(--space-3);
		padding: var(--space-2) var(--space-3);
		border: 1px solid var(--line);
		border-radius: var(--radius-sm);
		background: var(--surface-sunken);
		font-size: var(--text-caption);
	}
	.fname {
		flex: 1;
		min-width: 0;
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}
	.fsize {
		color: var(--text-faint);
		font-size: var(--text-caption);
		flex: none;
	}
	/* A long name wraps inside the alert instead of widening the card. */
	.refused {
		min-width: 0;
		overflow-wrap: anywhere;
	}
	.remove {
		display: inline-flex;
		align-items: center;
		justify-content: center;
		width: 44px;
		height: 44px;
		min-height: 44px;
		border: none;
		border-radius: var(--radius-sm);
		background: transparent;
		color: var(--text-muted);
		cursor: pointer;
		flex: none;
	}
	.remove:hover {
		background: var(--danger-soft);
		color: var(--danger);
	}
	.remove:focus-visible {
		outline: 2px solid var(--brand);
		outline-offset: 2px;
	}
</style>
