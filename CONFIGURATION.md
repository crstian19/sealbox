# Configuration reference

Every setting sealbox reads from the environment. For the short version and quick start, see the [README](README.md); for Helm, see [`charts/sealbox/README.md`](charts/sealbox/README.md).

The server is configured through environment variables only. An unset variable keeps its default; an
invalid one stops startup with an error naming the variable, so a typo never falls back silently.

Keep secrets (the session key, client secrets) in files or a secret store, not inline in a shell
command where they land in history. Variables marked "file variant" have a `_FILE` sibling: point it
at a file and the file wins. It is read once at startup, with surrounding whitespace trimmed.

On Kubernetes, set these through the Helm chart values instead; see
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
| `SEALBOX_MAX_STORED_BYTES` | `107374182400` (100 GiB) | Cap on the total bytes stored across all clients (secrets and request responses): each file's declared padded size plus the envelope, counted from the reservation on. A reservation over the cap answers `429` with `Retry-After` before anything is stored; the bytes return on burn, last read, expiry or a lapsed reservation. Set it to about half the disk or bucket; startup warns if the disk is smaller. | `0` (off), or one envelope's size to `1125899906842624` (1 PiB). |

The store's Lua scripts use the `#!lua flags=...` shebang, added in Redis OSS 7.0 and supported by
every Valkey release. Point `SEALBOX_VALKEY_URL` at Valkey or Redis 7.0+; older servers cannot parse
the scripts.

Set `maxmemory` on the Valkey server. Past 80% of it, creating a secret or request and sending an
answer get the uniform `503` until records are read, burned or expire; an upload already in flight
finishes up to 90%. The rest stays free for rate-limit counters and download grants, so opening a
secret never depends on how many others exist. Without `maxmemory` there is no such limit, and
startup logs a warning.

At `maxmemory` with `noeviction`, reads, burn and the janitor keep working; only paths that create a
record or upload bytes get the `503`. A full server also writes at most 20,000 file download grants
every ten minutes; past that, opening a secret with files answers `503` without spending a view.

`SEALBOX_MAX_STORED_BYTES` is the store's own account, not a limiter counter: it moves in the same
Valkey script (or memory mutex) as its record, so two reservations can't both fit into room for one.
It reclaims the bytes of records that expired with no call in between (the blob janitor sweeps the
same entries), and deleting a blob whose record is already gone doesn't double-count.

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

With `SEALBOX_VALKEY_URL` the counters live in the same Valkey as the store, so every replica counts
a client once (no setting chooses the backend) and each key carries a TTL. At `maxmemory` the limiter
creates at most 10,000 new keys a minute per limit, so a flood can't push a full Valkey into its
container limit: past that, a read from an unknown address or token passes uncounted, and a failed
read that can't be counted answers `503`.

IPv6 clients are grouped by /64, with a second `/48` bucket at ten times the limit (calls, creations
and the upload budget), since one customer can hold a whole `/48`.

Without a Valkey URL (`SEALBOX_DEV`, one process) the counters live in memory, bounded by
`SEALBOX_RATELIMIT_MAX_KEYS`. A limit check that can't reach Valkey answers the same uniform `503` a
store failure does: never a pass, never a `429`.

A few limits are fixed because they follow from the ones above: declared-but-unuploaded files are
forgotten after two minutes; one address may have two full-size creations declared at once; an upload
must bring 32 KiB every 30 s and finish within ten minutes (175 KiB/s for 100 MiB); a download link
lasts ten minutes and five times its file's size, counting only bytes sent, with 20 downloads per
address at once. Networks in `SEALBOX_RATELIMIT_EXEMPT_CIDRS` skip the per-address limits.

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
