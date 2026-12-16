<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="assets/lockup-horizontal-on-dark.svg">
    <img src="assets/lockup-horizontal-color.svg" alt="sealbox" width="300">
  </picture>
</p>

# sealbox

Self-hosted, open-source one-time secret sharing. Text and files are encrypted in your browser; the
server only stores ciphertext and burns it after the last view. A "request a secret" flow uses
post-quantum hybrid encryption (X-Wing: ML-KEM-768 + X25519).

> **Status: before 1.0.** Text, files, requests, login, the Helm chart and the terminal client all
> work. The cryptographic primitives are standard, but the protocol that joins them is our own and
> nobody outside the project has audited it yet.

- End-to-end encrypted: the key lives in the URL fragment and never reaches the server. As in any web
  app, you trust the server to send honest JavaScript; the terminal client does not need that trust.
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

Create a local `.env` with a random Valkey password and its connection URL, then start the stack:

```bash
umask 077
password="$(openssl rand -hex 24)"
printf 'VALKEY_PASSWORD=%s\nSEALBOX_VALKEY_URL=redis://:%s@valkey:6379/0\n' \
  "$password" "$password" > .env
docker compose up --build
```

The password stays in the gitignored `.env` and reaches the containers as an environment file. Use
a URL-safe value such as the hex string above: the password is embedded in the Valkey connection
URL. Both services run read-only with all capabilities dropped and `no-new-privileges`; temporary
directories are tmpfs mounts.

The app answers on `http://localhost:8080`. The Dockerfile exists only for local development;
release images come from ko (`.ko.yaml`).

## Configuration

The server reads its settings from environment variables and from nothing else. An unset variable
keeps its default; a set but invalid value fails the startup with an error that names the variable,
so a typo never falls back silently.

Secrets (the session key, the client secrets) belong in files or a secret store, never inline in a
shell command, where they end up in the shell history. The variables marked "file variant" have a
`_FILE` sibling: point it at a file and the file wins over the inline value. The file is read once
at startup and its content is trimmed of surrounding whitespace.

Kubernetes users set these through the Helm chart values instead of the environment; see
[`charts/sealbox/README.md`](charts/sealbox/README.md).

### Server and ports

| Variable | Default | What it does | Constraints |
|---|---|---|---|
| `SEALBOX_ADDR` | `:8080` | Listen address of the HTTP server. | `host:port`; must differ from `SEALBOX_METRICS_ADDR` unless the port is `0`. |
| `SEALBOX_METRICS_ADDR` | `:9090` | Listen address of the Prometheus `/metrics` listener, kept apart so metrics never ride the public ingress. | `host:port`; must differ from `SEALBOX_ADDR` unless the port is `0`. |
| `SEALBOX_LOG_LEVEL` | `info` | Log verbosity. | `debug`, `info`, `warn` or `error`, any case. |
| `SEALBOX_SHUTDOWN_DRAIN` | `5s` | How long `/readyz` answers 503 before the listeners close, so the load balancer stops routing to this replica first. | Go duration, `0s` to `60s`. |

### Store

| Variable | Default | What it does | Constraints |
|---|---|---|---|
| `SEALBOX_VALKEY_URL` | empty | Connection URL of the Valkey (or Redis) store. | `redis://`, `rediss://`, `valkey://` or `valkeys://`; may carry user, password and database. Required unless `SEALBOX_DEV=true`. Never logged. |
| `SEALBOX_VALKEY_ALLOW_EVICTION` | `false` | Starts even when Valkey's `maxmemory-policy` may drop a key. Every sealbox key carries a TTL, so any policy but `noeviction` (including every `volatile-*` one) can evict a live secret or the burn marker of a burned one. The startup reads `CONFIG GET maxmemory-policy maxmemory`; a server that blocks `CONFIG` only logs a warning. | Boolean. Leave it `false`: set `maxmemory-policy noeviction` on the Valkey server instead. |
| `SEALBOX_DEV` | `false` | Development mode: allows the in-memory store without Valkey, plain `http` for the OIDC issuer, the public URL and footer links, and the GitHub URL overrides. | Boolean. **Never in production**: data is lost on restart and the `https` checks are relaxed. |
| `SEALBOX_MAX_STORED_BYTES` | `107374182400` (100 GiB) | Cap on the bytes the store holds across every client, secrets and request responses: the declared padded size of the files plus the envelope, which counts at its largest size (143,390 bytes with the default limits) from the reservation on. A reservation that would pass it answers `429` with `Retry-After`, the same bytes as every other limit, before anything is stored. The bytes come back when a secret is burned or read for the last time, when a record expires and when a response reservation lapses. Set it to about half the disk or bucket that holds the files; the server warns at start when the disk is smaller than the cap. | `0` (off), or the size of one envelope to `1125899906842624` (1 PiB). |

The store's Lua scripts use the `#!lua flags=...` shebang, which Redis OSS added in 7.0 and every
Valkey release supports. Point `SEALBOX_VALKEY_URL` at Valkey or at Redis 7.0 or newer; older
servers cannot parse the scripts.

Set `maxmemory` on the Valkey server. When the memory in use passes 80% of it, creating a secret or a
request and sending an answer get the uniform `503` until secrets are read, burned or expire; an
upload that already started can still finish up to 90%. The rest stays free for rate-limit counters
and download grants, so opening a secret never depends on how many others exist. There is no separate
setting. Without `maxmemory` there is no such limit and the server logs a warning at startup.

With `maxmemory-policy noeviction` and `maxmemory` reached, reads,
burn and the janitor keep working for existing records, while paths that create a record or upload
bytes answer the uniform `503` until memory is freed. A full server also writes at most 20,000 file
download grants every ten minutes; past that, opening a secret with files answers `503` without
spending a view.

`SEALBOX_MAX_STORED_BYTES` is the store's own account, not a limiter counter: the count moves in the
same Valkey script (or under the same mutex in memory) as the record it belongs to, so two
reservations cannot both fit into room for one. The account also returns the bytes of records that
expired with no call in between, and the blob janitor sweeps the same entries on every run. Deleting
a blob whose record is already gone does not count again.

### Limits

| Variable | Default | What it does | Constraints |
|---|---|---|---|
| `SEALBOX_MAX_TEXT_BYTES` | `65536` | Largest plaintext text a secret may hold, in bytes. The envelope may take twice this plus 1 KiB per allowed file, which holds any text except one made largely of control characters. | `1` to `87377`. |
| `SEALBOX_DEFAULT_VIEWS` | `1` | View count of a new secret when the client asks for none. | `1` to `1000`, never above `SEALBOX_MAX_VIEWS`. |
| `SEALBOX_MAX_VIEWS` | `100` | Largest view count a new secret may ask for. | `1` to `1000`, never below `SEALBOX_DEFAULT_VIEWS`. |
| `SEALBOX_DEFAULT_EXPIRY` | `24h` | Lifetime of a new secret when the client asks for none. | Go duration, `1s` to `720h`, never above `SEALBOX_MAX_EXPIRY`. |
| `SEALBOX_MAX_EXPIRY` | `168h` | Longest lifetime a new secret may ask for. | Go duration, `1s` to `720h`, never below `SEALBOX_DEFAULT_EXPIRY`. |
| `SEALBOX_MAX_FAILED_ATTEMPTS` | `0` | Upper bound on the per-secret burn-after-N-wrong-attempts a creator may request (`0` = the feature is off and the ceiling is zero). It is opt-in per secret: the web app leaves it off, and the terminal client sets it with `share --max-failed N`. A read fails on a wrong password or a wrong key, so this caps online guessing; it never fires on the right reader. | `0` (off) to `20`. |
| `SEALBOX_MAX_FILE_BYTES` | `104857600` (100 MiB) | Largest plaintext size of one file, in bytes. | `1` to `1073741823`: the largest length whose declared padded size exists (its padding still fits the suite bound; 1 GiB does not). |
| `SEALBOX_MAX_UPLOAD_BYTES` | `134217728` (128 MiB) | Largest total declared padded size per secret, in bytes. | `1` to `2147483648` (2 GiB). |
| `SEALBOX_MAX_FILES` | `10` | Largest declared file count per secret. `0` means text only: secrets and request responses refuse any declared file with a `400` and the web UI hides attachments. | `0` to `50`. |

The file limits also bound the files of a request-a-secret response.

### Rate limits

| Variable | Default | What it does | Constraints |
|---|---|---|---|
| `SEALBOX_CALLS_PER_MINUTE` | `300` | Calls that name a secret or a request (open, read, status, file, answer, burn) allowed per IP per minute, whether they succeed or not. It is checked first, so it bounds the counters a client can create with made-up ids and tokens. Networks in `SEALBOX_RATELIMIT_EXEMPT_CIDRS` do not skip it. | `1` to `100000`. |
| `SEALBOX_CREATE_PER_IP` | `30` | Create attempts allowed per IP per hour. | `1` to `1000`. |
| `SEALBOX_PENDING_PER_IP` | `5` | Concurrent pending records allowed per IP, and concurrent file uploads. | `1` to `100`. |
| `SEALBOX_READ_PER_MINUTE` | `10` | Reads allowed per token and IP per minute. | `1` to `1000`. |
| `SEALBOX_FAILED_READS_PER_MINUTE` | `5` | Failed reads allowed per `(id, client IP)` per minute. | `1` to `100`. |
| `SEALBOX_FAILED_READS_PER_ID_PER_MINUTE` | `50` (10× `SEALBOX_FAILED_READS_PER_MINUTE`) | Failed reads allowed per id per minute across every client. The ceiling bounds a distributed guesser and is applied only when the read fails, so a client holding the right token always reads. Must be above `SEALBOX_FAILED_READS_PER_MINUTE`. | `1` to `1000`. |
| `SEALBOX_META_PER_MINUTE` | `60` | Status requests allowed per IP per minute. | `1` to `10000`. |
| `SEALBOX_RATELIMIT_MAX_KEYS` | `100000` | Cap on the keys the in-memory limiter keeps. Only used without `SEALBOX_VALKEY_URL`: in Valkey every counter carries a TTL instead. | `1000` to `10000000`. |
| `SEALBOX_UPLOAD_BYTES_PER_IP_PER_HOUR` | `1073741824` (1 GiB) | Budget of bytes one client may reserve per hour, files and envelopes, shared by the secret flow and the request responses. A reservation that does not fit answers `429` with `Retry-After` before anything is stored; the reservation count limits do not bound the bytes on their own. | `0` (off), or the size of one envelope to `1099511627776` (1 TiB). Networks in `SEALBOX_RATELIMIT_EXEMPT_CIDRS` skip it. |
| `SEALBOX_TRUSTED_PROXIES` | empty | Reverse proxies whose `X-Forwarded-For` header is trusted. | Comma-separated CIDRs or bare IPs. Empty means the header is ignored. |

With `SEALBOX_VALKEY_URL` the counters live in the same Valkey as the store, so every replica counts a
client once; no separate setting chooses the backend. Every counter key carries a TTL. At `maxmemory`
the limiter creates at most 10,000 new keys a minute for each kind of limit, so a flood cannot push a
full Valkey into its container limit: past that, a read from an unknown address or token passes
without being counted, and a failed read that cannot be counted answers `503`.

IPv6 clients are grouped by /64. The `/48` around each one has a second bucket with ten times the
limit, for calls, creations and the upload budget, because one customer can hold a whole `/48`.

Without a Valkey URL (`SEALBOX_DEV`, one process) the counters live
in memory and `SEALBOX_RATELIMIT_MAX_KEYS` bounds them. A limit check that cannot reach Valkey answers
the same uniform `503` a store failure gets: never a pass and never a `429`.

A few limits are fixed, because they follow from the ones above. Declared files that nobody uploads are
forgotten after two minutes, and one address may have two full-size creations declared at a time. An
upload must bring 32 KiB every 30 seconds and finish within ten minutes: 175 KiB/s for a 100 MiB file. A
download link works for ten minutes and five times the size of its file, counting only the bytes that
were sent, and one address runs 20 downloads at a time. Networks in `SEALBOX_RATELIMIT_EXEMPT_CIDRS` skip
the limits per address.

### Networks

| Variable | Default | What it does | Constraints |
|---|---|---|---|
| `SEALBOX_CREATE_ALLOWED_CIDRS` | empty | Networks allowed to create a secret or a request. Outside them creation returns `403` and the UI says so; reading, responding, managing and every other route stay open to everyone. Combines with login: both must pass. | Comma-separated CIDRs or bare IPs (IPv4 and IPv6). Empty allows every client. |
| `SEALBOX_RATELIMIT_EXEMPT_CIDRS` | empty | Networks that skip the per-IP creation and read rate limits, for a reverse proxy or a shared NAT address. The failed-attempt counters still apply, so guessing stays bounded. | Comma-separated CIDRs or bare IPs. Empty exempts nobody. |

Both lists use the same client address as the rate limits, so `SEALBOX_TRUSTED_PROXIES` decides whether
`X-Forwarded-For` counts. The ranges are never sent to a client and never logged.

### Files and blob storage

| Variable | Default | What it does | Constraints |
|---|---|---|---|
| `SEALBOX_BLOB_BACKEND` | `fs` | Backend that holds the encrypted files. | `fs` or `s3`. |
| `SEALBOX_BLOB_DIR` | empty (the working directory) | Root directory of the `fs` backend. | Absolute path to an existing, writable directory. |
| `SEALBOX_JANITOR_INTERVAL` | `5m` | How often the janitor sweeps blobs whose secret is gone. | Go duration, `0s` (sweep disabled) to `1h`. |
| `SEALBOX_S3_ENDPOINT` | empty | S3 endpoint. | `host:port`; required with `SEALBOX_BLOB_BACKEND=s3`. |
| `SEALBOX_S3_BUCKET` | empty | S3 bucket. | Required with `SEALBOX_BLOB_BACKEND=s3`. |
| `SEALBOX_S3_REGION` | empty | S3 region. | Optional. |
| `SEALBOX_S3_USE_SSL` | `true` | Uses HTTPS for S3. | `1`/`true`/`yes`/`on` or `0`/`false`/`no`/`off`; anything else stops startup. |
| `SEALBOX_S3_ACCESS_KEY` | empty | S3 access key. | Optional; required only by a bucket that asks for credentials. Never log it. |
| `SEALBOX_S3_SECRET_KEY` | empty | S3 secret key. | Same as the access key. Keep it in a secret store. |

A secret whose blob lives on a volume this instance cannot see is unreadable, so point every
replica at the same store.

With `SEALBOX_MAX_FILES=0` (text only) and no blob setting, the blob backend is not required at
start: the server runs without a blob store or janitor, and the file routes answer the uniform
`404`.

### Login

Login to create is optional; reading a secret never needs it. Both modes need `SEALBOX_PUBLIC_URL`
and `SEALBOX_SESSION_KEY`.

| Variable | Default | What it does | Constraints |
|---|---|---|---|
| `SEALBOX_AUTH` | `off` | Login mode for creating a secret. | `off`, `oidc` or `github`, any case. |
| `SEALBOX_PUBLIC_URL` | empty | Public URL of the instance, the base of the OAuth redirect URI. When it is an `https` URL and `SEALBOX_DEV` is off, every response carries `Strict-Transport-Security: max-age=31536000`. | `https` URL (plain `http` only with `SEALBOX_DEV=true`). Required when login is on. |
| `SEALBOX_AUTH_ALLOWED_DOMAINS` | empty | Email domains allowed to log in. | Comma-separated, exact match, lowercase, no wildcards. Empty allows any domain the provider returns. |
| `SEALBOX_SESSION_KEY` | empty | Base64 key that signs the session cookie. | At least 32 bytes after decoding. File variant: `SEALBOX_SESSION_KEY_FILE`. |
| `SEALBOX_SESSION_KEY_FILE` | empty | Path to a file with the base64 session key. | Wins over `SEALBOX_SESSION_KEY`. The file holds the base64 text. |
| `SEALBOX_SESSION_TTL` | `12h` | Absolute lifetime of a session. | Positive Go duration, at most `168h`. An idle session also expires after 2h. |
| `SEALBOX_OIDC_ISSUER` | empty | OIDC issuer URL. | `https` URL (plain `http` only with `SEALBOX_DEV=true`). Required for `oidc`. |
| `SEALBOX_OIDC_CLIENT_ID` | empty | OIDC client id. | Required for `oidc`. |
| `SEALBOX_OIDC_CLIENT_SECRET` | empty | OIDC client secret. | Required for `oidc`. File variant: `SEALBOX_OIDC_CLIENT_SECRET_FILE`. |
| `SEALBOX_OIDC_CLIENT_SECRET_FILE` | empty | Path to a file with the OIDC client secret. | Wins over `SEALBOX_OIDC_CLIENT_SECRET`. |
| `SEALBOX_OIDC_SCOPES` | `openid email profile` | Scopes requested from the OIDC provider. | Space-separated. |
| `SEALBOX_GITHUB_CLIENT_ID` | empty | GitHub OAuth app client id. | Required for `github`. |
| `SEALBOX_GITHUB_CLIENT_SECRET` | empty | GitHub OAuth app secret. | Required for `github`. File variant: `SEALBOX_GITHUB_CLIENT_SECRET_FILE`. |
| `SEALBOX_GITHUB_CLIENT_SECRET_FILE` | empty | Path to a file with the GitHub app secret. | Wins over `SEALBOX_GITHUB_CLIENT_SECRET`. |
| `SEALBOX_GITHUB_ORGS` | empty | GitHub organizations a user must belong to. | Comma-separated. `github` needs this or `SEALBOX_GITHUB_ALLOW_ANY=true`. |
| `SEALBOX_GITHUB_ALLOW_ANY` | `false` | Allows any GitHub user when `SEALBOX_GITHUB_ORGS` is empty. | Boolean. |
| `SEALBOX_GITHUB_URL` | `https://github.com` | Base URL of the GitHub web service (login and token exchange). | `https` URL. Only allowed with `SEALBOX_DEV=true`. |
| `SEALBOX_GITHUB_API_URL` | `https://api.github.com` | Base URL of the GitHub REST API. | `https` URL. Only allowed with `SEALBOX_DEV=true`. |

Both GitHub URL overrides are refused outside dev on purpose: an override an attacker controls
would hand them the OAuth code.

### Request a secret

| Variable | Default | What it does | Constraints |
|---|---|---|---|
| `SEALBOX_REQUEST_MAX_TTL` | `720h` | Longest lifetime a request-a-secret link may ask for. | Go duration, `1s` to `720h`, never below the fixed `168h` default. |

### Branding

| Variable | Default | What it does | Constraints |
|---|---|---|---|
| `SEALBOX_BRAND_NAME` | `sealbox` | Instance name shown in the UI. | 1 to 40 characters, no control characters, no leading or trailing space. |
| `SEALBOX_BRAND_LOGO` | empty | Path to the logo file, read once at startup. | png, webp or svg by content, at most 256 KiB. Empty keeps the sealbox mark. |
| `SEALBOX_BRAND_FAVICON` | empty | Path to the favicon file, read once at startup. | png, webp or svg by content, at most 64 KiB. Empty keeps the embedded favicon. |
| `SEALBOX_BRAND_CSS` | empty | Path to a stylesheet that overrides the `--brand*` custom properties. | At most 32 KiB. |
| `SEALBOX_BRAND_PRESET` | `terminal` | Instance default sealbox colour preset: the theme seed (and so the primary colour and the seal's flipper) plus the favicon and app icons. The picker presets are `terminal` (acid green `#B4F23A`), `lacre` (wax red `#E0412F`) and `ciruela` (pink `#FF7A9A`). A configured `SEALBOX_BRAND_CSS` still sets the default brand colour. | `terminal`, `lacre` or `ciruela`. |
| `SEALBOX_THEME_PICKER` | `true` | Theme picker in the header: a person picks one seed colour, the style and the appearance. The brand preset is the default seed. | Boolean. `false` hides the picker and locks the palette and style to the instance defaults (the brand stylesheet when set, else `SEALBOX_BRAND_PRESET`, and `SEALBOX_THEME_STYLE`). |
| `SEALBOX_THEME_STYLE` | `neutral` | Instance default theme style. `neutral` keeps surfaces, cards, fields and text plain white/near-black and uses the brand colour only as the accent (primary action, selected states, links, focus ring and the flipper). `material` tints the whole interface from the seed, Material You style. A person can switch styles in the picker unless it is locked. | `neutral` or `material`. |
| `SEALBOX_INTRO` | `short` | Explainer below the create form. `full` adds what the server can see and common questions, `short` shows only the three steps, `off` hides it. The form stays first and unchanged. | `full`, `short` or `off`. |
| `SEALBOX_DEFAULT_LANG` | `en` | Default UI language. | `en`, `es`, `fr`, `de` or `pt`. |
| `SEALBOX_FOOTER_LINKS` | empty | Links shown in the footer. | Up to 5 `Label\|https://url` entries; labels up to 40 characters; `https` only (`http` only with `SEALBOX_DEV=true`). |

The sealbox mark stays in the footer whatever the branding.

### Audit

The content-free audit log records who did what and never the secret, its id or its content.

| Variable | Default | What it does | Constraints |
|---|---|---|---|
| `SEALBOX_AUDIT` | `off` | Audit log sink. | `off`, `stdout` or `file`, any case. |
| `SEALBOX_AUDIT_FILE` | empty | Path of the JSON-lines audit log. | Absolute path, created with mode `0600`. Required when `SEALBOX_AUDIT=file`, refused otherwise. |
| `SEALBOX_AUDIT_IP` | `false` | Adds the client IP to every audit event. | Boolean. That is personal data: document the decision before turning it on. |

## Take down a link

An operator who receives a report can burn a secret or a request by its id without its key, using
the server binary with the server environment (the same `SEALBOX_VALKEY_URL` and blob backend
settings):

```bash
sealbox admin burn <id-or-link>
```

The command needs `SEALBOX_VALKEY_URL`: without it the binary refuses to guess, because the
in-memory store belongs to the running server process. In Kubernetes, run it inside the server
deployment (the ko release image puts the binary at `/ko-app/sealbox`):

```bash
kubectl exec -n <namespace> deploy/sealbox -- /ko-app/sealbox admin burn <id-or-link>
```

With the local compose file (the Dockerfile image uses `/sealbox`):

```bash
docker compose exec sealbox /sealbox admin burn <id-or-link>
```

The argument is a raw 22-character id or a link to the secret, request, private request or manage
page. A link without its `#fragment` is enough: ask reporters to send only the link without the
fragment (or just the id) and never the key fragment. If a full link with a `#fragment` is pasted,
the fragment is dropped before parsing and is never printed. A malformed id or link is a usage error
on stderr (exit `2`) and prints no `not found`; bad usage exits `2` too.

The command loads the same configuration as the server, deletes the record, its grants and
tombstones atomically in the store, gives its reserved bytes back to the stored-bytes account and
removes its blobs. A well-formed id that does not exist prints `not found` on stdout and exits `0`;
a burned one prints `burned` and exits `0`. If the blob cleanup fails after the store burn, it says
`burned, but its files could not be removed now: the server removes them on its next sweep` on
stderr and exits `1`. It opens no HTTP endpoint, needs no token, does not list ids and never logs
the id. The terminal client's `burn` command is separate: it burns one secret through the API with
its manage link.

## The terminal client

`sealbox-cli` is a second client, written in Go, that talks to any sealbox server. It does not trust
what the server sends (the browser has to trust the JavaScript it loads), and it derives every key
locally like the web UI does.

```sh
sealbox-cli share --server https://sealbox.example --expiry 24h < secret.txt  # prints the link
sealbox-cli open "$link" > secret.txt                                       # reads it once
sealbox-cli open "$link" --output secret.txt                                # or write it to a new 0600 file
sealbox-cli share --file report.pdf --file keys.zip --text "a note"         # send files, with a note
sealbox-cli open "$link" --output-dir ~/received                            # save the files and the note
sealbox-cli request --server https://sealbox.example                         # a public link to send
sealbox-cli respond "$public_link" < answer.txt                              # answer it
sealbox-cli respond --file report.pdf --text "the Q3 files" "$public_link"   # or answer with files
sealbox-cli answer "$private_link"                                           # read the answer
sealbox-cli answer "$private_link" --output answer.txt                       # or save the answer to a new 0600 file
sealbox-cli answer "$private_link" --output-dir ~/received                   # save an answer with files
sealbox-cli status "$manage_link"                                            # state, views, timestamps
sealbox-cli burn "$manage_link"                                              # burn it early
```

`--expiry` and `--ttl` accept a Go duration such as `24h` or `48h`, or whole days such as `3d` or
`7d`. Mixed values such as `1d12h`, and negative, zero or overflowing durations, are refused before
any API call.

The secret text and the links meant for piping go to stdout; labels, prompts and errors go to
stderr. A password is mixed into the key before anything is uploaded, so a wrong one is simply a
wrong read token and does not burn the secret.

### Files from the terminal

`share --file PATH` and `respond --file PATH` (repeat `--file` for more files) stream regular files
of any size the server accepts, one encrypted chunk at a time. `open --output-dir DIR` and
`answer --output-dir DIR` save them again.

Sending:

- The recipient sees the base name and the size, never the path. Two files with the same base name are
  refused before anything is created: rename one.
- The text is an optional note: `--text`, `--text-file FILE`, or `--text-file -` to read stdin. With
  `--file`, stdin is read **only** with `--text-file -`; a pipe without it is ignored, so a script whose
  stdin stays open never hangs. `stderr` (or `note` with `--json`) says whether a note went along.
- The number of files and their sizes are checked against the server limits first. A server with
  `SEALBOX_MAX_FILES=0` refuses files (`refused`, exit 6).
- If a file cannot be sent or changes size while it is read, nothing is shared and no link is printed.
  For `respond`, everything that can fail is checked before the declaration; once declared nobody else
  can answer until the reservation lapses. A failed upload or completion answers nothing, and the
  error says the request opens again after the reservation lapses. Nothing lets the client cancel the
  reservation.

Saving:

- DIR must exist and must not be writable by group or others. The password, DIR and the room for the
  declared sizes (written as zeros, then overwritten) are checked before the view is spent. An answer
  with files is refused before its single view is spent when `--output-dir` is missing, and the error
  names the flag.
- Names come from the sender, so only the last path element is kept, without control or invisible
  characters and at most 255 bytes long. A leading dot or dash gets a `_` in front: `.env` is saved as
  `_.env`. The text is saved as `note.txt`.
- Nothing is overwritten. A name that is taken, or used twice in the secret or answer, gets a number:
  `report (1).pdf`.
- A file gets its final name only after its last byte is verified; until then it is a hidden
  `.sealbox-*.partial` file, which only a killed process leaves behind. All files have mode `0600`.
- A dropped download continues with the same view. If a file still fails, the others are kept, and the
  command exits 1 and lists what was saved and what was not.

A transfer stops after one minute without progress, and after 15 minutes per file in any case.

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
| `share` | `link`, `expires_at`, `views`, and `manage_link` with `--manage`; with `--file`: also `files` (`name`, `bytes`) and `note` (whether there is one) |
| `open` | `text`, `views_left`; with `--output`: `path`, `bytes`, `views_left` and no `text`; with `--output-dir`: `files` (`name`, `path`, `bytes`), `note` (the same fields, absent without one), `views_left` and no `text` |
| `request` | `public_link`, `private_link`, `expires_at` |
| `respond` | `sent`; with `--file`: also `files` (`name`, `bytes`) and `note` (whether there is one) |
| `answer` | `text`; with `--output`: `path`, `bytes` and no `text`; with `--output-dir`: `files` (`name`, `path`, `bytes`), `note` (the same fields, absent without one), `failed`, `views_left` and no `text` |
| `status` | `state`, `views_left`, `views_total`, `created_at`, `expires_at`, and `first_read_at` / `burned_at` when set |
| `burn` | `burned`, `already_read` |

Exit codes and error codes:

| Exit | Meaning | `error.code` |
|---|---|---|
| 0 | success | — |
| 1 | any other failure | `error`, `unreachable` |
| 2 | the caller can fix it | `usage`, `invalid_link`, `no_prompt` |
| 5 | the uniform not found: wrong link, wrong key, wrong password, expired, burned, already opened, already answered | `not_found` |
| 6 | refused | `key_mismatch`, `plain_http`, `login_required`, `wrong_host`, `refused` |
| 7 | rate limited, with `retry_after` in seconds in the error object | `rate_limited` |

Codes and fields are added, never renamed or repurposed. `open --output FILE` and
`answer --output FILE` create a new file with mode `0600` and `O_EXCL` before spending a view, so
they never overwrite an existing file or follow a symlink. Before the read they reserve room for the
maximum text size (zeros, fsynced), then overwrite it and truncate to the content length; the file
is removed if the reservation, the read or the write fails. The result carries the path and byte
count instead of the text.

When `open --output-dir` or `answer --output-dir` saves only some of the files, the object has
`"ok": false` with `error`, and also a `result` with what was saved and a `failed` list (`name`,
`error`): the view is spent, so the caller needs both.

Two rules keep an agent from hanging or leaking:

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
`respond_request` (public link, text), `secret_status` (manage link: state, views and timestamps,
never content) and `burn_secret` (manage link: `burned: true` and `already_read`; burns the secret
early and cannot be undone). `share_secret` only seals text that is already in the model's
context: when a person holds the secret, use `create_request`; when it is in a file, use
`sealbox-cli share --text-file`. Without `--files-dir`, `create_request` returns the private link
of the request for the human who asked for it: the model should hand it over and only open it when
asked to. With `--files-dir`, the model keeps the private link, sends only the public link to the
human who has the secret, and collects the answer with `save_answer`. Expiry and ttl take the same
whole-day syntax as the CLI (`3d`, `7d`). Every tool error is the JSON error object of the contract
(`code`, `exit`, `message`), including schema errors such as a wrong argument type or an unknown
argument (`code: "usage"`, exit 2); messages name the tool argument, never a CLI flag. `views`
accepts a whole number or a whole number written as a string (`"3"`); anything else is a usage
error.

Every tool carries a title and MCP annotations: `secret_status` is read-only and idempotent and
`burn_secret` is idempotent; `share_secret`, `create_request` and `respond_request` are not
destructive; `burn_secret`, `open_secret`, `read_answer`, `save_answer` and `save_secret` are
destructive because they spend or delete; all of them are open world because they talk to a server.

Two more tools put a secret in the model's context **and in the provider's logs**: `open_secret`
(link, optional password) and `read_answer` (private link). They are off by default and only appear
with `--allow-read`:

```json
"args": ["mcp", "--server", "https://sealbox.example", "--allow-read"]
```

Reading burns a view, and a secret that passed through a model's context cannot be burned again.
Enable them only when the person running the client wants the model to read secrets.

#### Use a secret without reading it

Two local file tools appear only when the operator starts the server with `--files-dir DIR`:

- `save_answer(private_link, name)` opens the answer once and writes it to `DIR/name`; it returns
  only `path` and `bytes`, never the content or a hash of it. An answer with file attachments is
  refused before the view is spent, as `read_answer` also does: the MCP tools save text only.
- `save_secret(link, optional password, name)` does the same for a secret link.

```json
"args": ["mcp", "--server", "https://sealbox.example", "--files-dir", "/run/user/1000/sealbox-files"]
```

MCP file access is write-only: no sealbox tool reads a local file. DIR must be a dedicated, private
directory that holds only saved secrets, **never your home directory or a repository**. DIR must
exist and must not be writable by group or others (`chmod 700 DIR`), and the server refuses to start
otherwise. Every file access goes through an `os.Root` on DIR; absolute names, `..` and symlinks
that leave DIR are refused. New files are created with mode `0600` and `O_EXCL`: an existing file or
symlink is never overwritten or followed. The target is created before the view is spent, and room
for the maximum text size is reserved (written as zeros, fsynced) before the read; after the read
the content overwrites it and the file is truncated to its length. Any failure removes the file, so
a padded zero file is never left behind.

Sealbox's tools cannot read saved files back, but a shell or another file tool can, so delete the
saved file after use. To share the text of a file you already have, use
`sealbox-cli share --text-file FILE`.

The recommended flow for a model that needs a credential:

1. `create_request`; send only the public link to the human who has the credential and keep the
   private link.
2. The human answers through the public link.
3. `save_answer(private_link, name)` writes the text into DIR and returns only the path.
4. The model uses the file with its own tools, for example as a credentials file or an environment
   file, without its content entering the conversation.
5. The model deletes the file when it is done.

The model never chooses DIR and never sees the secret text; it only learns the path and byte
count. Every file error message carries the path, never the content, key or token.

## License

[AGPL-3.0](LICENSE). You can run sealbox for free, internally or publicly, and brand it as you like.
If you modify the code and offer it to others over a network, you must publish your changes under the
same license.

The passphrase wordlist and the icon geometry ship from elsewhere under their own terms; see
[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md).
