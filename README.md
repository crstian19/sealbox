<p align="center">
  <img src="assets/lockup-horizontal-badge.svg" alt="sealbox" width="320">
</p>

# sealbox

Self-hosted, open-source one-time secret sharing. You paste a secret or drop in a
few files, sealbox encrypts them in your browser, and the link opens exactly once
before the server burns it. A separate "request a secret" flow uses post-quantum
hybrid encryption (X-Wing: ML-KEM-768 + X25519).

> **Status: before 1.0.** Text, files, requests, login, the Helm chart, and the
> terminal client all work. The crypto is built from standard pieces, but the
> protocol that joins them is our own and nobody outside the project has audited
> it yet.

- **End-to-end encrypted.** The key lives in the link's `#fragment` and never
  reaches the server. As with any web app, you trust the server to send honest
  JavaScript. The terminal client doesn't even need that.
- **Branding is in the core.** Name, logo, colours, and custom CSS, not a paid
  tier.
- **One Go binary** with the web UI baked in. Valkey or Redis for the secrets, S3
  or local disk for the files.
- **Container image and Helm chart** are included.

📖 **Full documentation lives at [docs.sealbox.fyi](https://docs.sealbox.fyi).**

## Run it

The fastest way to try sealbox is Docker Compose. Drop a random Valkey password
into a gitignored `.env`, then start the stack:

```bash
umask 077
password="$(openssl rand -hex 24)"
printf 'VALKEY_PASSWORD=%s\nSEALBOX_VALKEY_URL=redis://:%s@valkey:6379/0\n' \
  "$password" "$password" > .env
docker compose up --build
```

sealbox answers on `http://localhost:8080`. For Kubernetes, use the
[Helm chart](https://docs.sealbox.fyi/guides/helm/).

## Configure

sealbox needs one Valkey URL to start. Everything else has a sane default:

```bash
SEALBOX_VALKEY_URL=redis://valkey:6379/0
```

The full environment-variable reference is at
[docs.sealbox.fyi/reference/configuration](https://docs.sealbox.fyi/reference/configuration/),
and in the repo at
[`site/src/content/docs/reference/configuration.md`](site/src/content/docs/reference/configuration.md).

## Terminal client

`sealbox-cli` talks to any sealbox server and derives every key on your own
machine, so it never has to trust the server's JavaScript:

```sh
sealbox-cli share --server https://sealbox.example --expiry 24h < secret.txt
sealbox-cli open "$link" > secret.txt
```

The [terminal client guide](https://docs.sealbox.fyi/guides/cli/) covers files,
the request flow, and how to install it.

## AI agents

Agents are first-class callers. Every command takes `--json` with a stable
contract, and `sealbox-cli mcp` speaks the Model Context Protocol. An agent can
even hand a credential to a tool without the secret ever entering the model's
context. See [AI agents and MCP](https://docs.sealbox.fyi/guides/mcp/).

## Take down a link

An operator can burn a reported secret by its id, without its key:

```bash
sealbox admin burn <id-or-link>
```

The [take-down guide](https://docs.sealbox.fyi/guides/admin/) has the details.

## Releases

Versions come from Conventional Commits. releaser-pleaser opens a release PR with
the changelog, and merging it cuts the release (a tag plus a GitHub release).
Images are built with [ko](https://github.com/ko-build/ko) at
`ghcr.io/crstian19/sealbox`, and a tag also publishes the terminal client as
static binaries built with [GoReleaser](https://goreleaser.com).

## How it was built

sealbox is built with heavy use of AI coding assistants. The security decisions,
the threat model, and what the server is allowed to see are human.

## License

[AGPL-3.0](LICENSE). Run it for free, internally or publicly, and brand it however
you like. If you change the code and offer it to others over a network, publish
your changes under the same license. A few third-party pieces (the passphrase
wordlist, the icon geometry) ship under their own terms. See
[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
