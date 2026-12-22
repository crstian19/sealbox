---
title: Configuration
description: Every environment variable the sealbox server reads.
---

sealbox is configured entirely through environment variables. Leave one unset
and it keeps its default. Set one to something invalid and the server refuses to
start, with an error that names the variable, so a typo never slips through as a
silent fallback.

Keep secrets (the session key, the client secrets) in a file or a secret store,
not inline in a shell command where they'd land in your history. Any variable
marked "file variant" has a `_FILE` sibling: point that at a file and the file
wins. The file is read once at startup, with surrounding whitespace trimmed.

On Kubernetes, set all of this through the Helm chart values instead. See
[Deploy with Helm](/guides/helm/).

## Server and ports

| Variable | Default | What it does | Constraints |
|---|---|---|---|
| `SEALBOX_ADDR` | `:8080` | Listen address of the HTTP server. | `host:port`. Must differ from `SEALBOX_METRICS_ADDR` unless the port is `0`. |
| `SEALBOX_METRICS_ADDR` | `:9090` | Listen address of the Prometheus `/metrics` listener, kept apart so metrics never ride the public ingress. | `host:port`. Must differ from `SEALBOX_ADDR` unless the port is `0`. |
| `SEALBOX_LOG_LEVEL` | `info` | Log verbosity. | `debug`, `info`, `warn` or `error`, any case. |
| `SEALBOX_SHUTDOWN_DRAIN` | `5s` | How long `/readyz` answers 503 before the listeners close, so the load balancer stops routing to this replica first. | Go duration, `0s` to `60s`. |

## Store

| Variable | Default | What it does | Constraints |
|---|---|---|---|
| `SEALBOX_VALKEY_URL` | empty | Connection URL of the Valkey (or Redis) store. | `redis://`, `rediss://`, `valkey://`, or `valkeys://`, and it may carry a user, password, and database. Required unless `SEALBOX_DEV=true`. Never logged. |
| `SEALBOX_VALKEY_ALLOW_EVICTION` | `false` | Starts even when Valkey's `maxmemory-policy` may drop a key. Every sealbox key carries a TTL, so any policy but `noeviction` can evict a live secret or a burn marker. | Boolean. Leave it `false`: set `maxmemory-policy noeviction` on the Valkey server instead. |
| `SEALBOX_DEV` | `false` | Development mode: allows the in-memory store without Valkey, plain `http` for the OIDC issuer and public URL, and the GitHub URL overrides. | Boolean. **Never in production**: data is lost on restart and the `https` checks are relaxed. |
| `SEALBOX_MAX_STORED_BYTES` | `107374182400` (100 GiB) | Cap on the total bytes stored across all clients. A reservation over the cap answers `429` with `Retry-After` before anything is stored. The bytes return on burn, last read, expiry, or a lapsed reservation. | `0` (off), or one envelope's size to `1125899906842624` (1 PiB). |

Point `SEALBOX_VALKEY_URL` at Valkey or Redis **7.0+**: the store's Lua scripts
use the `#!lua flags=…` shebang, which older servers cannot parse. Set
`maxmemory` on the Valkey server with policy `noeviction`.

## Limits

| Variable | Default | What it does | Constraints |
|---|---|---|---|
| `SEALBOX_MAX_TEXT_BYTES` | `65536` | Largest plaintext a secret may hold, in bytes. | `1` to `87377`. |
| `SEALBOX_DEFAULT_VIEWS` | `1` | View count of a new secret when the client asks for none. | `1` to `1000`, never above `SEALBOX_MAX_VIEWS`. |
| `SEALBOX_MAX_VIEWS` | `100` | Largest view count a new secret may ask for. | `1` to `1000`, never below `SEALBOX_DEFAULT_VIEWS`. |
| `SEALBOX_DEFAULT_EXPIRY` | `24h` | Lifetime of a new secret when the client asks for none. | Go duration, `1s` to `720h`, never above `SEALBOX_MAX_EXPIRY`. |
| `SEALBOX_MAX_EXPIRY` | `168h` | Longest lifetime a new secret may ask for. | Go duration, `1s` to `720h`, never below `SEALBOX_DEFAULT_EXPIRY`. |
| `SEALBOX_MAX_FAILED_ATTEMPTS` | `0` | Ceiling on the per-secret burn-after-N-wrong-attempts a creator may request (`0` = off). Opt-in per secret. The web app leaves it off, and the terminal client sets it with `share --max-failed N`. It caps online guessing and never fires on the right reader. | `0` (off) to `20`. |
| `SEALBOX_MAX_FILE_BYTES` | `104857600` (100 MiB) | Largest plaintext size of one file, in bytes. | `1` to `1073741823`. |
| `SEALBOX_MAX_UPLOAD_BYTES` | `134217728` (128 MiB) | Largest total declared padded size per secret, in bytes. | `1` to `2147483648` (2 GiB). |
| `SEALBOX_MAX_FILES` | `10` | Largest declared file count per secret. `0` means text only. | `0` to `50`. |

## Rate limits

| Variable | Default | What it does | Constraints |
|---|---|---|---|
| `SEALBOX_CALLS_PER_MINUTE` | `300` | Calls that name a secret or request (open, read, status, file, answer, burn) per IP per minute, success or not. | `1` to `100000`. |
| `SEALBOX_CREATE_PER_IP` | `30` | Create attempts allowed per IP per hour. | `1` to `1000`. |
| `SEALBOX_PENDING_PER_IP` | `5` | Concurrent pending records allowed per IP, and concurrent file uploads. | `1` to `100`. |
| `SEALBOX_READ_PER_MINUTE` | `10` | Reads allowed per token and IP per minute. | `1` to `1000`. |
| `SEALBOX_FAILED_READS_PER_MINUTE` | `5` | Failed reads allowed per `(id, client IP)` per minute. | `1` to `100`. |
| `SEALBOX_FAILED_READS_PER_ID_PER_MINUTE` | `50` | Failed reads allowed per id per minute across every client. Bounds a distributed guesser, and applies only on failed reads. Must be above `SEALBOX_FAILED_READS_PER_MINUTE`. | `1` to `1000`. |
| `SEALBOX_META_PER_MINUTE` | `60` | Status requests allowed per IP per minute. | `1` to `10000`. |
| `SEALBOX_RATELIMIT_MAX_KEYS` | `100000` | Cap on the keys the in-memory limiter keeps (only without `SEALBOX_VALKEY_URL`). | `1000` to `10000000`. |
| `SEALBOX_UPLOAD_BYTES_PER_IP_PER_HOUR` | `1073741824` (1 GiB) | Byte budget one client may reserve per hour, files and envelopes. | `0` (off), or one envelope to `1099511627776` (1 TiB). |
| `SEALBOX_TRUSTED_PROXIES` | empty | Reverse proxies whose `X-Forwarded-For` is trusted. | Comma-separated CIDRs or bare IPs. Empty means the header is ignored. |

With `SEALBOX_VALKEY_URL` the counters live in the same Valkey, so every replica
counts a client once and each key carries a TTL. Without it (dev, one process)
they live in memory.

## Networks

| Variable | Default | What it does | Constraints |
|---|---|---|---|
| `SEALBOX_CREATE_ALLOWED_CIDRS` | empty | Networks allowed to create a secret or request. Outside them, creation returns `403`, and reading and managing stay open. Combines with login. | Comma-separated CIDRs or bare IPs. Empty allows everyone. |
| `SEALBOX_RATELIMIT_EXEMPT_CIDRS` | empty | Networks that skip the per-IP creation and read limits (a proxy or shared NAT). Failed-attempt counters still apply. | Comma-separated CIDRs or bare IPs. Empty exempts nobody. |

## Files and blob storage

| Variable | Default | What it does | Constraints |
|---|---|---|---|
| `SEALBOX_BLOB_BACKEND` | `fs` | Backend that holds the encrypted files. | `fs` or `s3`. |
| `SEALBOX_BLOB_DIR` | empty (working dir) | Root directory of the `fs` backend. | Absolute path to an existing, writable directory. |
| `SEALBOX_JANITOR_INTERVAL` | `5m` | How often the janitor sweeps blobs whose secret is gone. | Go duration, `0s` (off) to `1h`. |
| `SEALBOX_S3_ENDPOINT` | empty | S3 endpoint. | `host:port`. Required with `s3`. |
| `SEALBOX_S3_BUCKET` | empty | S3 bucket. | Required with `s3`. |
| `SEALBOX_S3_REGION` | empty | S3 region. | Optional. |
| `SEALBOX_S3_USE_SSL` | `true` | Uses HTTPS for S3. | Boolean. |
| `SEALBOX_S3_ACCESS_KEY` | empty | S3 access key. | Required only by a bucket that asks for credentials. Never logged. |
| `SEALBOX_S3_SECRET_KEY` | empty | S3 secret key. | Keep it in a secret store. |

Point every replica at the same store. With `SEALBOX_MAX_FILES=0` (text only)
and no blob setting, the server runs without a blob store and the file routes
answer the uniform `404`.

## Login

Login to create is optional. Reading a secret never needs it. Both modes need
`SEALBOX_PUBLIC_URL` and `SEALBOX_SESSION_KEY`.

| Variable | Default | What it does | Constraints |
|---|---|---|---|
| `SEALBOX_AUTH` | `off` | Login mode for creating a secret. | `off`, `oidc` or `github`. |
| `SEALBOX_PUBLIC_URL` | empty | Public URL of the instance, the base of the OAuth redirect. `https` adds HSTS. | `https` URL (`http` only with `SEALBOX_DEV=true`). Required when login is on. |
| `SEALBOX_AUTH_ALLOWED_DOMAINS` | empty | Email domains allowed to log in. | Comma-separated, exact, lowercase. Empty allows any. |
| `SEALBOX_SESSION_KEY` | empty | Base64 key that signs the session cookie. | At least 32 bytes once decoded. Has a `SEALBOX_SESSION_KEY_FILE` variant. |
| `SEALBOX_SESSION_KEY_FILE` | empty | Path to a file holding the base64 session key. | Wins over `SEALBOX_SESSION_KEY`. The file holds the base64 text. |
| `SEALBOX_SESSION_TTL` | `12h` | Absolute lifetime of a session (idle sessions also expire after 2h). | Positive Go duration, ≤ `168h`. |
| `SEALBOX_OIDC_ISSUER` | empty | OIDC issuer URL. | `https` URL. Required for `oidc`. |
| `SEALBOX_OIDC_CLIENT_ID` | empty | OIDC client id. | Required for `oidc`. |
| `SEALBOX_OIDC_CLIENT_SECRET` | empty | OIDC client secret. | Required for `oidc`. Has a `SEALBOX_OIDC_CLIENT_SECRET_FILE` variant. |
| `SEALBOX_OIDC_CLIENT_SECRET_FILE` | empty | Path to a file holding the OIDC client secret. | Wins over `SEALBOX_OIDC_CLIENT_SECRET`. |
| `SEALBOX_OIDC_SCOPES` | `openid email profile` | Scopes requested from the provider. | Space-separated. |
| `SEALBOX_GITHUB_CLIENT_ID` | empty | GitHub OAuth app client id. | Required for `github`. |
| `SEALBOX_GITHUB_CLIENT_SECRET` | empty | GitHub OAuth app secret. | Required for `github`. Has a `SEALBOX_GITHUB_CLIENT_SECRET_FILE` variant. |
| `SEALBOX_GITHUB_CLIENT_SECRET_FILE` | empty | Path to a file holding the GitHub app secret. | Wins over `SEALBOX_GITHUB_CLIENT_SECRET`. |
| `SEALBOX_GITHUB_ORGS` | empty | GitHub organizations a user must belong to. | Comma-separated. Needs this or `SEALBOX_GITHUB_ALLOW_ANY=true`. |
| `SEALBOX_GITHUB_ALLOW_ANY` | `false` | Allows any GitHub user when `SEALBOX_GITHUB_ORGS` is empty. | Boolean. |
| `SEALBOX_GITHUB_URL` | `https://github.com` | Base URL of the GitHub web service, for login and token exchange. | `https` URL. Only allowed with `SEALBOX_DEV=true`, since an override an attacker controls would hand them the OAuth code. |
| `SEALBOX_GITHUB_API_URL` | `https://api.github.com` | Base URL of the GitHub REST API. | `https` URL. Only allowed with `SEALBOX_DEV=true`. |

## Request a secret

| Variable | Default | What it does | Constraints |
|---|---|---|---|
| `SEALBOX_REQUEST_MAX_TTL` | `720h` | Longest lifetime a request-a-secret link may ask for. | Go duration, `1s` to `720h`, never below the fixed `168h` default. |

## Branding

| Variable | Default | What it does | Constraints |
|---|---|---|---|
| `SEALBOX_BRAND_NAME` | `sealbox` | Instance name shown in the UI. | 1–40 chars, no control characters. |
| `SEALBOX_BRAND_LOGO` | empty | Path to the logo file, read once at startup. | png, webp or svg, ≤ 256 KiB. |
| `SEALBOX_BRAND_FAVICON` | empty | Path to the favicon file. | png, webp or svg, ≤ 64 KiB. |
| `SEALBOX_BRAND_CSS` | empty | Stylesheet overriding the `--brand*` custom properties. | ≤ 32 KiB. |
| `SEALBOX_BRAND_PRESET` | `terminal` | Default colour preset (theme seed + favicon/app icons): `terminal` (acid green `#B4F23A`), `lacre` (wax red `#E0412F`), `ciruela` (pink `#FF7A9A`). | `terminal`, `lacre` or `ciruela`. |
| `SEALBOX_THEME_PICKER` | `true` | Theme picker in the header. `false` locks the palette and style to the instance defaults. The light and dark button stays. | Boolean. |
| `SEALBOX_THEME_STYLE` | `neutral` | Default theme style. `neutral` uses the brand colour only as an accent. `material` tints the whole UI from the seed. | `neutral` or `material`. |
| `SEALBOX_INTRO` | `short` | Explainer below the create form: `full`, `short` or `off`. | `full`, `short` or `off`. |
| `SEALBOX_DEFAULT_LANG` | `en` | UI language for visitors whose browser lists none of the supported ones. | `en`, `es`, `fr`, `de` or `pt`. |
| `SEALBOX_FOOTER_LINKS` | empty | Footer links. | Up to 5 `Label\|https://url` entries. |

The sealbox mark stays in the footer whatever the branding.

## Audit

The content-free audit log records who did what and never the secret, its id or
its content.

| Variable | Default | What it does | Constraints |
|---|---|---|---|
| `SEALBOX_AUDIT` | `off` | Audit log sink. | `off`, `stdout` or `file`. |
| `SEALBOX_AUDIT_FILE` | empty | Path of the JSON-lines audit log. | Absolute path, mode `0600`. Required when `SEALBOX_AUDIT=file`. |
| `SEALBOX_AUDIT_IP` | `false` | Adds the client IP to every audit event. | Boolean. That is personal data: document the decision before turning it on. |
