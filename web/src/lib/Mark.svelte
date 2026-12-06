<script lang="ts">
// The sealbox mark: a box whose lid is held shut by a round seal on its
// front edge. Same geometry as static/favicon.svg.
let { size = 22 }: { size?: number } = $props()
</script>

<svg width={size} height={size} viewBox="0 0 32 32" aria-hidden="true" focusable="false">
	<rect x="4" y="9" width="24" height="18" rx="3.5" fill="none" stroke="currentColor" stroke-width="2.2" />
	<path d="M4 15h24" stroke="currentColor" stroke-width="2.2" />
	<circle cx="16" cy="15" r="4.6" fill="currentColor" />
	<circle cx="16" cy="15" r="1.6" fill="var(--surface, #fff)" />
</svg>
