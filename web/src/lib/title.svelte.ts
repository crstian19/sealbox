// The document title of the current route and state (WCAG 2.4.2). Every page
// sets its own translated title as it changes state; the layout appends the
// instance name, so the tab strip and the screen-reader page announcement say
// what this page is instead of the brand alone. Titles carry no secret id,
// token or content: only the static, translated page words.

export const docTitle = $state({ title: '' })

/** setTitle records the current page's own title, without the instance name. */
export function setTitle(title: string): void {
	docTitle.title = title
}
