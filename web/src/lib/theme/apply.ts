// Paint a generated palette. The CSP the build emits (vite.config.ts, mode
// hash) allows a script only from this origin or by hash, so app.html cannot
// carry an early inline script that paints the theme. The tokens go through the
// CSSOM instead: setting a custom property on <html> is a style mutation the
// CSP never sees, it needs no <style> element, and it wins over every
// stylesheet rule, a mounted brand stylesheet included.

import type { ThemeTokens } from './scheme'

/** applyTokens writes the palette and the colour scheme on <html>. */
export function applyTokens(tokens: ThemeTokens, dark: boolean): void {
	const root = document.documentElement
	for (const name of Object.keys(tokens)) {
		const value = tokens[name]
		if (value !== undefined) root.style.setProperty(name, value)
	}
	// color-scheme drives the scrollbars, the caret and the native controls of
	// the chosen mode, not of the operating system.
	root.style.setProperty('color-scheme', dark ? 'dark' : 'light')
}

/** clearTokens removes the palette, so the stylesheet values apply again. */
export function clearTokens(tokens: ThemeTokens): void {
	const root = document.documentElement
	for (const name of Object.keys(tokens)) root.style.removeProperty(name)
	root.style.removeProperty('color-scheme')
}
