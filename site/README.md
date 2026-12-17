# sealbox docs site

The documentation site for sealbox, published at **https://docs.sealbox.fyi**.

Built with [Astro Starlight](https://starlight.astro.build/). The API reference
is generated from the server's OpenAPI document with
[starlight-openapi](https://starlight-openapi.vercel.app/).

## Develop

```sh
cd site
bun install
bun run dev
```

## Build

```sh
bun run build   # static output in site/dist/
```

## Deploy

The site is a Cloudflare Pages project **connected to this repository** (Git
integration), so Cloudflare builds and deploys it itself — no CI workflow or API
token. Build settings:

| Setting | Value |
|---|---|
| Production branch | `main` |
| Root directory | `site` |
| Build command | `bun run build` |
| Build output directory | `dist` |

Every push to `main` deploys production; every pull request gets its own preview
URL.

## Updating the API reference

`src/schemas/sealbox-openapi.json` is the OpenAPI document the server serves at
`/api/openapi.json`. Refresh it when the API changes.
