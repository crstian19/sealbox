<script lang="ts">
// The sealbox mark, in the polarity the app painted: theme.svelte.ts reports
// the palette in force, so a fixed dark choice keeps the dark artwork even
// when the operating system says light. The element that wraps the mark (the
// header link, the footer signature) carries the accessible name, so the image
// itself is decorative.
import { logoFile, logoWidth, type Variant } from '#lib/logo.ts'
import { painted } from '#lib/theme/theme.svelte.ts'

let {
	variant = 'symbol',
	height = 22,
}: { variant?: Variant; height?: number } = $props()

let src = $derived(logoFile(variant, painted.dark))
let width = $derived(logoWidth(variant, height))
</script>

<img {src} {width} {height} alt="" aria-hidden="true" />
