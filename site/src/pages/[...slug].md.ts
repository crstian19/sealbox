import type { APIRoute } from 'astro';
import { getCollection } from 'astro:content';

// Serve each docs page as raw Markdown: append `.md` to any page URL.
export async function getStaticPaths() {
	const docs = await getCollection('docs');
	return docs.map((entry) => ({
		params: { slug: entry.id },
		props: { title: entry.data.title, body: entry.body ?? '' },
	}));
}

export const GET: APIRoute = ({ props }) => {
	const { title, body } = props as { title: string; body: string };
	return new Response(`# ${title}\n\n${body}`.trim() + '\n', {
		headers: { 'Content-Type': 'text/markdown; charset=utf-8' },
	});
};
