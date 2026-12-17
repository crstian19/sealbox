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

Pushes to `main` that touch `site/**` are built and deployed to Cloudflare Pages
by `.github/workflows/docs.yml`.

## Updating the API reference

`src/schemas/sealbox-openapi.json` is the OpenAPI document the server serves at
`/api/openapi.json`. Refresh it when the API changes.
