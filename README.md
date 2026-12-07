# sealbox

Self-hosted, open-source one-time secret sharing. Text and files are encrypted in your browser; the
server only stores ciphertext and burns it after the last view. A "request a secret" flow uses
post-quantum hybrid encryption (X-Wing: ML-KEM-768 + X25519).

> **Status: early development.** Text secrets work end to end; files, login and the Helm chart are
> in progress.

- Zero knowledge: keys live in the URL fragment and never reach the server.
- Branding (name, logo, colours, custom CSS) is part of the core, not a paid tier.
- One Go binary with the web UI embedded; Valkey/Redis for secrets, S3 or disk for files.
- Container image and Helm chart.

## Releases

Versions come from Conventional Commits: releaser-pleaser opens a release PR (`chore(main):
release vX.Y.Z`) with the changelog, and merging it is the release (tag plus GitHub release).
Nobody bumps a version or pushes a tag by hand.

Container images are built with [ko](https://github.com/ko-build/ko) and published at
`ghcr.io/crstian19/sealbox` (multi-arch, amd64 and arm64): the version tag on a release and
`main` plus `sha-<commit>` on every push to `main`.

A tag also publishes the terminal client as static binaries with
[GoReleaser](https://goreleaser.com) (`.goreleaser.yaml`): linux, macOS and Windows, amd64 plus
arm64 on linux and macOS, next to a `checksums.txt`.

## Run locally with Docker Compose

```bash
docker compose up --build
```

The app answers on `http://localhost:8080`. The Dockerfile exists only for local development;
release images come from ko (`.ko.yaml`).

## The terminal client

`sealbox-cli` is a second client, written in Go, that talks to any sealbox server. It does not trust
what the server sends (the browser has to trust the JavaScript it loads), and it derives every key
locally like the web UI does.

```sh
sealbox-cli share --server https://sealbox.example --expiry 24h < secret.txt  # prints the link
sealbox-cli open "$link" > secret.txt                                       # reads it once
sealbox-cli request --server https://sealbox.example                         # a public link to send
sealbox-cli respond "$public_link" < answer.txt                              # answer it
sealbox-cli answer "$private_link"                                           # read the answer
```

The secret text and the links meant for piping go to stdout; labels, prompts and errors go to
stderr. A password is mixed into the key before anything is uploaded, so a wrong one is simply a
wrong read token and does not burn the secret.

### Install

The release archives are static binaries (`CGO_ENABLED=0`), so they run anywhere without a runtime
or dependencies:

```sh
version=1.2.3   # the release tag without the "v"
base=https://github.com/crstian19/sealbox/releases/download/v${version}
curl -fsSLO "$base/sealbox-cli_${version}_linux_amd64.tar.gz"   # or darwin_arm64, windows_amd64.zip
curl -fsSLO "$base/checksums.txt"
sha256sum --ignore-missing -c checksums.txt                     # shasum -a 256 -c on macOS
tar -xzf "sealbox-cli_${version}_linux_amd64.tar.gz" sealbox-cli
./sealbox-cli --version
```

`checksums.txt` covers every archive of the release, so `--ignore-missing` verifies the ones you
downloaded and says nothing about the rest. `--version` prints one line,
`sealbox-cli version <version>`.

With a Go toolchain, install straight from the module (the build stamps the module version, so
`--version` still reports a real one):

```sh
go install github.com/crstian19/sealbox/cmd/sealbox-cli@latest
```

## Use with AI agents

The main callers of `sealbox-cli` are agents, so the interface is a contract: every command takes
`--json`, prints exactly one object on stdout, and exits with a stable code. `--json`, `--json=1`
and `--json=True` all mean JSON; text is never HTML-escaped, so a link or a secret reads back
unchanged.

```json
{"ok": true, "result": {"link": "https://…/s/<id>#1.<key>", "expires_at": "2026-01-01T00:00:00Z", "views": 1}}
{"ok": false, "error": {"code": "not_found", "exit": 5, "message": "not found: the link is wrong, it expired, or it was already used"}}
```

The result of each command (`--json`):

| Command | `result` |
|---|---|
| `share` | `link`, `expires_at`, `views`, and `manage_link` with `--manage` |
| `open` | `text`, `views_left` |
| `request` | `public_link`, `private_link`, `expires_at` |
| `respond` | `sent` |
| `answer` | `text` |

Exit codes and error codes:

| Exit | Meaning | `error.code` |
|---|---|---|
| 0 | success | — |
| 1 | any other failure | `error`, `unreachable` |
| 2 | the caller can fix it | `usage`, `invalid_link`, `no_prompt` |
| 5 | the uniform not found: wrong link, wrong key, wrong password, expired, burned, already opened, already answered | `not_found` |
| 6 | refused | `key_mismatch`, `plain_http`, `login_required`, `wrong_host`, `refused` |
| 7 | rate limited, with `retry_after` in seconds in the error object | `rate_limited` |

Codes and fields are added, never renamed or repurposed. Two rules keep an agent from hanging or
leaking:

- **Passwords never come from a flag value or the environment.** Use `--password-file` (it must not
  be readable by group or others; `chmod 600` it) or let the command ask on the terminal. With
  `--json` it never prompts: a needed password without `--password-file` fails with `no_prompt`
  (exit 2) instead of waiting for a human who is not there.
- **Nothing is interactive.** There are no confirmations, and a group command without a subcommand
  exits 2.

### MCP server

`sealbox-cli mcp` speaks the [Model Context Protocol](https://modelcontextprotocol.io) on stdin and
stdout, so an MCP client (a coding agent or a desktop assistant) can call sealbox as tools. Point it at your server (or set
`SEALBOX_SERVER`); the URL is fixed for the session and a link that names another host is refused.

```json
{
  "mcpServers": {
    "sealbox": {
      "command": "sealbox-cli",
      "args": ["mcp", "--server", "https://sealbox.example"]
    }
  }
}
```

Tools: `share_secret` (text, views, expiry, optional password), `create_request` (ttl),
`respond_request` (public link, text) and `secret_status` (manage link: state, views and timestamps,
never content). `create_request` returns the private link of the request: the model should give it to
the human and only open it when asked to.

Two more tools put a secret in the model's context **and in the provider's logs**: `open_secret`
(link, optional password) and `read_answer` (private link). They are off by default and only appear
with `--allow-read`:

```json
"args": ["mcp", "--server", "https://sealbox.example", "--allow-read"]
```

Reading burns a view, and a secret that passed through a model's context cannot be burned again.
Enable them only when the person running the client wants the model to read secrets.

## License

[AGPL-3.0](LICENSE). You can run sealbox for free, internally or publicly, and brand it as you like.
If you modify the code and offer it to others over a network, you must publish your changes under the
same license.
