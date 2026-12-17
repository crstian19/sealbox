// @ts-check
import { defineConfig } from 'astro/config';
import starlight from '@astrojs/starlight';
import starlightOpenAPI, { openAPISidebarGroups } from 'starlight-openapi';
import starlightThemeRapide from 'starlight-theme-rapide';
import starlightLlmsTxt from 'starlight-llms-txt';

// https://astro.build/config
export default defineConfig({
	site: 'https://docs.sealbox.fyi',
	integrations: [
		starlight({
			title: 'sealbox',
			description: 'Self-hosted one-time secret sharing with end-to-end encryption.',
			logo: {
				light: './src/assets/sealbox-lockup-light.svg',
				dark: './src/assets/sealbox-lockup-dark.svg',
				replacesTitle: true,
			},
			favicon: '/favicon.svg',
			customCss: ['./src/styles/sealbox.css'],
			components: {
				PageTitle: './src/components/PageTitle.astro',
			},
			social: [{ icon: 'github', label: 'GitHub', href: 'https://github.com/crstian19/sealbox' }],
			plugins: [
				starlightThemeRapide(),
				starlightLlmsTxt({
					projectName: 'sealbox',
					description:
						'Self-hosted, open-source one-time secret sharing with end-to-end encryption.',
				}),
				starlightOpenAPI([
					{
						base: 'api',
						label: 'API reference',
						schema: './src/schemas/sealbox-openapi.json',
					},
				]),
			],
			sidebar: [
				{
					label: 'Start here',
					items: [
						{ label: 'What is sealbox', slug: '' },
						{ label: 'Quickstart', slug: 'guides/quickstart' },
					],
				},
				{
					label: 'Guides',
					items: [
						{ label: 'Deploy with Helm', slug: 'guides/helm' },
						{ label: 'Terminal client', slug: 'guides/cli' },
						{ label: 'AI agents and MCP', slug: 'guides/mcp' },
						{ label: 'Take down a link', slug: 'guides/admin' },
					],
				},
				{
					label: 'Reference',
					items: [
						{ label: 'Configuration', slug: 'reference/configuration' },
						{ label: 'Security model', slug: 'reference/security' },
						...openAPISidebarGroups,
					],
				},
			],
		}),
	],
});
