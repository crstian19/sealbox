<p align="center">
  <img src="assets/lockup-horizontal-badge.svg" alt="sealbox" width="320">
</p>

# sealbox

One-time secrets you can self-host. The browser encrypts the text and files; the server only ever
holds ciphertext and deletes it after the last view. A "request a secret" flow uses post-quantum
hybrid encryption (X-Wing: ML-KEM-768 + X25519).

> **Status: before 1.0.** Text, files, requests, login, the Helm chart and the terminal client all
> work. The primitives are standard, but the protocol that joins them is our own and has not had an
> external audit yet.

- **End-to-end encrypted.** The key lives in the URL fragment and never reaches the server. As in any
  web app you trust the server to send honest JavaScript; the terminal client does not.
- **Branding is in the core**, not a paid tier: name, logo, colours and custom CSS.
- **One Go binary** with the web UI embedded; Valkey/Redis for secrets, S3 or disk for files.
- **Container image, Helm chart and a terminal client** built for scripts and AI agents.

## Run it

Locally with Docker Compose — write a random Valkey password into a gitignored `.env`, then start:

```bash
umask 077
password="$(openssl rand -hex 24)"
printf 'VALKEY_PASSWORD=%s\nSEALBOX_VALKEY_URL=redis://:%s@valkey:6379/0\n' \
  "$password" "$password" > .env
docker compose up --build
```

The app answers on `http://localhost:8080`. Both services run read-only, drop all capabilities and
keep temp files on tmpfs. The Dockerfile is for local development only; release images come from
[ko](https://github.com/ko-build/ko).

On Kubernetes, use the Helm chart: [`charts/sealbox/README.md`](charts/sealbox/README.md).

## Configure

The server is configured through environment variables only. An unset one keeps its default; an
invalid one stops startup with an error that names it. The one setting a real deployment needs is
`SEALBOX_VALKEY_URL`; everything else has a sensible default.

**Full reference: [CONFIGURATION.md](CONFIGURATION.md)** — the store, limits, rate limits, blob
storage, login (OIDC and GitHub), branding and the audit log.

Login to create is optional and off by default; reading a secret never needs it.

## Take down a link

An operator can burn a secret or request by id, without its key, using the server binary with the
server's environment:

```bash
sealbox admin burn <id-or-link>          # or, in the cluster:
kubectl exec -n <ns> deploy/sealbox -- /ko-app/sealbox admin burn <id-or-link>
```

The argument is a 22-character id or any link to the secret; the `#fragment` (the key) is not needed,
so ask reporters for the link without it. It needs `SEALBOX_VALKEY_URL`, opens no HTTP endpoint,
needs no token, lists no ids and never logs the id. A missing id prints `not found` (exit `0`), a
burned one prints `burned`.

## Terminal client

`sealbox-cli` is a second client, in Go, that talks to any sealbox server. Unlike the browser, which
must trust the JavaScript it loads, it derives every key locally and never trusts what the server
sends.

```sh
sealbox-cli share --server https://sealbox.example --expiry 24h < secret.txt  # prints the link
sealbox-cli open "$link" > secret.txt                                         # reads it once
sealbox-cli share --file report.pdf --file keys.zip --text "a note"           # send files
sealbox-cli open "$link" --output-dir ~/received                              # save files + note
sealbox-cli request --server https://sealbox.example                          # a public link to send
sealbox-cli respond "$public_link" < answer.txt                               # answer it
sealbox-cli answer "$private_link"                                            # read the answer
sealbox-cli status "$manage_link"                                             # state, views, times
sealbox-cli burn "$manage_link"                                               # burn it early
```

Files stream one encrypted chunk at a time, at any size the server allows; saved files land under
`DIR` with mode `0600`, never overwriting. A password is mixed into the key locally, so a wrong one
is just a wrong read token and never burns the secret. `--expiry` and `--ttl` take a Go duration
(`24h`) or whole days (`3d`, `7d`).

Install from a release (static binaries, `CGO_ENABLED=0`):

```sh
version=1.2.3   # the release tag without the "v"
base=https://github.com/crstian19/sealbox/releases/download/v${version}
curl -fsSLO "$base/sealbox-cli_${version}_linux_amd64.tar.gz"   # or darwin_arm64, windows_amd64.zip
curl -fsSLO "$base/checksums.txt" && sha256sum --ignore-missing -c checksums.txt
tar -xzf "sealbox-cli_${version}_linux_amd64.tar.gz" sealbox-cli
```

Or `go install github.com/crstian19/sealbox/cmd/sealbox-cli@latest`.

## AI agents and MCP

Every CLI command takes `--json` and prints exactly one object on stdout with a stable exit code, so
an agent can drive it as a contract:

```json
{"ok": true, "result": {"link": "https://…/s/<id>#1.<key>", "expires_at": "…", "views": 1}}
{"ok": false, "error": {"code": "not_found", "exit": 5, "message": "not found: …"}}
```

Exit `0` success, `2` the caller can fix it (`usage`, `invalid_link`, `no_prompt`), `5` the uniform
not found, `6` refused, `7` rate limited. Passwords never come from a flag or the environment, and
nothing is interactive, so an agent cannot hang or leak one.

`sealbox-cli mcp` speaks the [Model Context Protocol](https://modelcontextprotocol.io), exposing
sealbox as tools (`share_secret`, `create_request`, `respond_request`, `secret_status`,
`burn_secret`):

```json
{ "mcpServers": { "sealbox": { "command": "sealbox-cli", "args": ["mcp", "--server", "https://sealbox.example"] } } }
```

By default the tools never put a secret in the model's context: a model collects answers through a
request link and writes them to a private `--files-dir` it cannot read back, so a credential reaches
a file without entering the conversation. Tools that do read a secret (`open_secret`, `read_answer`)
appear only with `--allow-read`.

## Releases

Versions come from Conventional Commits: releaser-pleaser opens a release PR, and merging it tags the
release. The `v*` tag publishes the multi-arch image (`ghcr.io/crstian19/sealbox`, built with ko) and
the terminal client's static binaries for linux, macOS and Windows (GoReleaser), with a
`checksums.txt`. Every push to `main` also publishes `main` and `sha-<commit>` image tags.

## License

[AGPL-3.0](LICENSE). Run sealbox for free, internally or publicly, and brand it as you like; if you
modify it and offer it to others over a network, publish your changes under the same license. The
passphrase wordlist and the icon geometry ship under their own terms; see
[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
