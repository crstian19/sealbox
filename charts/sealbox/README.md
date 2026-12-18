# sealbox Helm Chart

Helm chart for sealbox — self-hosted secret sharing with end-to-end encryption.

## Prerequisites

- Helm 3.8+
- Kubernetes 1.26+
- A Valkey instance or the bundled Valkey StatefulSet (enabled by default)

## Installation

```bash
helm install sealbox charts/sealbox
```

## Configuration

The following table lists the configurable parameters.

| Key | Type | Default | Description |
|-----|------|---------|-------------|
| nameOverride | string | `""` | Override the chart name used in resource names. |
| fullnameOverride | string | `""` | Override the full resource name. |
| image.repository | string | `ghcr.io/crstian19/sealbox` | Container image repository. |
| image.tag | string | `""` | Image tag. Defaults to the chart's appVersion. |
| image.digest | string | `""` | Image digest (sha256:...). When set, the tag is ignored. |
| pullPolicy | string | `IfNotPresent` | Image pull policy. |
| imagePullSecrets | list | `[]` | Secrets for private registries. |
| replicas | int | `1` | Number of sealbox replicas. |
| config.logLevel | string | `info` | Log level: debug, info, warn or error. |
| config.shutdownDrain | string | `5s` | How long /readyz answers 503 before the listeners close. |
| config.maxTextBytes | int | `65536` | Maximum plaintext text size in bytes. |
| config.defaultViews | int | `1` | Default view count for new secrets. |
| config.maxViews | int | `100` | Maximum view count for new secrets. |
| config.defaultExpiry | string | `24h` | Default secret lifetime. |
| config.maxExpiry | string | `168h` | Maximum secret lifetime. |
| config.requestMaxTTL | string | `720h` | Maximum lifetime a request-a-secret may ask for (never below 168h). |
| config.maxFailedAttempts | int | `0` | Failed read attempts before burn (0 disables). |
| config.maxFileBytes | int | `104857600` | Maximum plaintext size of one file in bytes. |
| config.maxUploadBytes | int | `134217728` | Maximum total declared padded size per secret in bytes. |
| config.maxFiles | int | `10` | Maximum declared file count per secret (0 means text only, no file attachments). |
| config.maxStoredBytes | int | `5368709120` | Global cap on the bytes (files and envelopes) the store holds across every client, secrets and request responses (0 turns it off). Keep it at about half the blob volume. |
| config.trustedProxies | list | `[]` | CIDRs of the reverse proxies allowed to set X-Forwarded-For. |
| config.createAllowedCIDRs | list | `[]` | CIDRs (or bare IPs) allowed to create a secret or a request; empty allows every client. |
| config.rateLimitExemptCIDRs | list | `[]` | CIDRs (or bare IPs) that skip the per-IP creation and read rate limits; empty exempts nobody. |
| config.rateLimit | object | `{}` | Per-IP rate limits; unset keys keep the server defaults. `callsPerMinute` limits the calls that name a secret or a request per client (default 300). `uploadBytesPerIPPerHour` sets the hourly budget of declared padded bytes per client (default 1 GiB, 0 = off). |
| extraEnv | list | `[]` | Extra environment variables for the container. |
| extraVolumes | list | `[]` | Extra pod volumes, e.g. a Secret with a private CA bundle. |
| extraVolumeMounts | list | `[]` | Extra container volume mounts, paired with `extraVolumes`. |
| auth.mode | string | `off` | Login to create: `off`, `oidc` or `github`. |
| auth.publicURL | string | `""` | Public https URL of the instance (required when auth is on). |
| auth.existingSecret | string | `""` | Secret holding the session key and the client secret (required when auth is on). |
| auth.sessionKeyKey | string | `session-key` | Key in that Secret with the base64 session signing key. |
| auth.sessionTTL | string | `12h` | Absolute session lifetime. |
| auth.allowedDomains | string | `""` | Comma-separated allowed email domains. |
| auth.oidc.issuer | string | `""` | OIDC issuer URL (required when `auth.mode=oidc`). |
| auth.oidc.clientID | string | `""` | OIDC client id (required when `auth.mode=oidc`). |
| auth.oidc.scopes | string | `openid email profile` | Requested OIDC scopes. |
| auth.oidc.clientSecretKey | string | `oidc-client-secret` | Key in `auth.existingSecret` with the OIDC client secret. |
| auth.github.clientID | string | `""` | GitHub OAuth app client id (required when `auth.mode=github`). |
| auth.github.orgs | string | `""` | Comma-separated allowed GitHub organizations. |
| auth.github.allowAny | bool | `false` | Allow any GitHub user when `orgs` is empty. |
| auth.github.clientSecretKey | string | `github-client-secret` | Key in `auth.existingSecret` with the GitHub app secret. |
| audit.mode | string | `off` | Audit log: `off`, `stdout` or `file`. |
| audit.file | string | `/var/lib/sealbox/audit/audit.jsonl` | Log path when `audit.mode=file`. |
| audit.recordIP | bool | `false` | Include the client IP in every audit event (personal data). |
| audit.existingClaim | string | `""` | Existing PVC for the log when `audit.mode=file`. |
| audit.persistence.enabled | bool | `false` | Create a PVC for the log when `audit.mode=file`. |
| audit.persistence.size | string | `1Gi` | PVC storage request. |
| audit.persistence.storageClass | string | `""` | Storage class for the PVC. |
| blob.backend | string | `fs` | Blob store backend: `fs` or `s3`. |
| blob.dir | string | `/var/lib/sealbox/blobs` | Root directory of the `fs` backend. |
| blob.janitorInterval | string | `5m` | Janitor sweep interval (0s disables the sweep). |
| blob.fs.emptyDirSizeLimit | string | `10Gi` | Size limit of the `emptyDir` that holds the files when there is no claim. |
| blob.fs.existingClaim | string | `""` | Existing PVC mounted at `blob.dir`. |
| blob.fs.persistence.enabled | bool | `false` | Create a PVC for the blobs. |
| blob.fs.persistence.size | string | `10Gi` | PVC storage request. |
| blob.fs.persistence.storageClass | string | `""` | Storage class for the PVC. |
| blob.s3.endpoint | string | `""` | S3 endpoint, host:port (required when `blob.backend=s3`). |
| blob.s3.bucket | string | `""` | S3 bucket (required when `blob.backend=s3`). |
| blob.s3.region | string | `""` | S3 region. |
| blob.s3.useSSL | bool | `true` | Use HTTPS for S3. |
| blob.s3.existingSecret | string | `""` | Secret holding the S3 credentials (empty sends none). |
| blob.s3.accessKeyKey | string | `access-key` | Key in that Secret with the access key. |
| blob.s3.secretKeyKey | string | `secret-key` | Key in that Secret with the secret key. |
| brand.name | string | `""` | Instance name shown in the UI (empty keeps `sealbox`). |
| brand.defaultLang | string | `en` | Default UI language: `en`, `es`, `fr`, `de` or `pt`. |
| brand.preset | string | `terminal` | Instance default sealbox colour preset: `terminal`, `lacre` or `ciruela`. Sets the default theme seed (and the seal's flipper colour) plus the static favicon and app icons. |
| brand.themePicker | bool | `true` | Show the theme picker: the palette is generated from the colour a person picks, the brand preset by default. `false` hides it and locks the palette to the instance default. |
| brand.themeStyle | string | `neutral` | Instance default theme style: `neutral` (plain surfaces, the brand colour only as the accent) or `material` (the whole interface tinted from the seed). Locked when `brand.themePicker` is `false`. |
| brand.intro | string | `short` | Explainer below the create form: `full` (steps, what the server can see and common questions), `short` (the three steps) or `off`. |
| brand.footerLinks | list | `[]` | Footer links as `Label\|https://url` (at most 5). |
| brand.existingConfigMap | string | `""` | ConfigMap with the brand files, mounted read-only. |
| brand.logoKey | string | `""` | Key in that ConfigMap with the logo (png, webp or svg). |
| brand.faviconKey | string | `""` | Key in that ConfigMap with the favicon. |
| brand.cssKey | string | `""` | Key in that ConfigMap with the stylesheet. |
| valkey.bundled.enabled | bool | `true` | Bundled Valkey StatefulSet. |
| valkey.bundled.image.repository | string | `valkey/valkey` | Valkey image repository. |
| valkey.bundled.image.tag | string | `9.2` | Valkey image tag. |
| valkey.bundled.image.digest | string | `sha256:1789cb...` | Valkey image digest. |
| valkey.bundled.replicas | int | `1` | Valkey replicas (single expected). |
| valkey.bundled.password | string | `""` | Valkey password (generated on first install if empty). Mutually exclusive with `valkey.bundled.existingSecret`. |
| valkey.bundled.existingSecret | string | `""` | Existing Secret holding the bundled Valkey password; the chart then renders no password Secret. The password must be URL-safe. |
| valkey.bundled.passwordKey | string | `password` | Key inside `valkey.bundled.existingSecret` holding the password. |
| valkey.bundled.maxmemory | string | `192mb` | Maximum memory before the bundled Valkey refuses writes (bytes, kb, mb or gb; `0` keeps it unlimited). Keep it below the memory limit: 192mb is about 75% of the 256Mi limit. New secrets stop at four fifths of it: from about 800 of the largest text to at least 50,000 short ones. |
| valkey.bundled.persistence.enabled | bool | `false` | Persist Valkey data on a PVC. |
| valkey.bundled.persistence.size | string | `1Gi` | PVC storage request. |
| valkey.bundled.persistence.storageClass | string | `""` | Storage class for PVC. |
| valkey.allowEviction | bool | `false` | Start even when the Valkey maxmemory-policy may evict a key; set the policy to `noeviction` instead. |
| valkey.external.host | string | `""` | Host of the external store. Required when `valkey.bundled.enabled` is false. |
| valkey.external.port | int | `6379` | Port of the external store. |
| valkey.external.db | int | `0` | Database index the store uses. |
| valkey.external.username | string | `""` | Username for ACL auth. Empty uses the default user. |
| valkey.external.tls | bool | `false` | Connect over TLS (`rediss://`). |
| valkey.external.existingSecret | string | `""` | Secret holding the external store password. Empty connects with no password. The password never goes in values. |
| valkey.external.passwordKey | string | `redis-password` | Key inside `valkey.external.existingSecret` holding the password. |
| service.type | string | `ClusterIP` | Main HTTP service type. |
| service.port | int | `8080` | Main service port. |
| service.annotations | object | `{}` | Annotations for the main HTTP service. |
| metrics.enabled | bool | `true` | Create a separate Service for /metrics. |
| metrics.port | int | `9090` | Metrics listener port. |
| metrics.annotations | object | `{}` | Annotations for the metrics service. |
| serviceMonitor.enabled | bool | `false` | Create a Prometheus Operator ServiceMonitor. |
| serviceMonitor.namespace | string | `""` | Namespace where Prometheus lives. |
| serviceMonitor.interval | string | `30s` | Scrape interval. |
| serviceMonitor.labels | object | `{}` | Labels for the ServiceMonitor. |
| grafanaDashboard.enabled | bool | `false` | Create a ConfigMap for the Grafana dashboard sidecar. |
| grafanaDashboard.namespace | string | `""` | Dashboard ConfigMap namespace (empty uses the release namespace). |
| grafanaDashboard.label | string | `grafana_dashboard` | Label key watched by the Grafana sidecar. |
| grafanaDashboard.labelValue | string | `"1"` | Value of the sidecar discovery label. |
| grafanaDashboard.folder | string | `""` | Grafana folder annotation (empty uses the default folder). |
| grafanaDashboard.labels | object | `{}` | Additional dashboard ConfigMap labels. |
| grafanaDashboard.annotations | object | `{}` | Additional dashboard ConfigMap annotations. |
| prometheusRule.enabled | bool | `false` | Create a PrometheusRule with on-call alerts. |
| prometheusRule.namespace | string | `""` | PrometheusRule namespace (empty uses the release namespace). |
| prometheusRule.labels | object | `{}` | Labels for PrometheusRule selection. |
| prometheusRule.errorRatioThreshold | float | `0.05` | 5xx response ratio that triggers the error alert. |
| prometheusRule.latencyP95Threshold | float | `1` | p95 latency threshold in seconds. |
| prometheusRule.rateLimitThreshold | float | `10` | 429 responses per second that trigger the rate-limit alert. |
| ingress.enabled | bool | `false` | Create an Ingress. |
| ingress.className | string | `""` | Ingress class name. |
| ingress.hosts | list | `[]` | Host rules. |
| ingress.annotations | object | `{}` | Extra annotations. |
| ingress.tls | list | `[]` | TLS block. |
| gatewayRoute.enabled | bool | `false` | Create a Gateway API HTTPRoute. |
| gatewayRoute.parentRefs | list | `[]` | Parent refs. |
| gatewayRoute.hostnames | list | `[]` | Hostnames. |
| gatewayRoute.annotations | object | `{}` | Annotations. |
| networkPolicy.enabled | bool | `false` | Create NetworkPolicy objects. |
| networkPolicy.metricsNamespace | string | `""` | Namespace allowed to scrape /metrics. |
| networkPolicy.ingressSelector | object | `{}` | Extra podSelector labels for ingress rule. |
| networkPolicy.extraEgress | list | `[]` | Extra egress rules (OIDC issuer, S3 endpoint...). |
| podDisruptionBudget.minAvailable | int | `null` | Minimum available replicas. |
| podDisruptionBudget.maxUnavailable | int | `1` | Maximum unavailable replicas. |
| nodeSelector | object | `{}` | Node selector. |
| tolerations | list | `[]` | Tolerations. |
| affinity | object | `{}` | Affinity rules. |
| resources.requests.cpu | string | `100m` | CPU request. |
| resources.requests.memory | string | `128Mi` | Memory request. |
| resources.limits.memory | string | `512Mi` | Memory limit (used for GOMEMLIMIT). |
| podAnnotations | object | `{}` | Annotations for the pod. |
| podSecurityContext | object | see values.yaml | Pod security context. |
| securityContext | object | see values.yaml | Container security context. |
| serviceAccount.create | bool | `true` | Create a ServiceAccount. |
| serviceAccount.name | string | `""` | ServiceAccount name. |
| serviceAccount.annotations | object | `{}` | ServiceAccount annotations. |

## Valkey

By default a bundled Valkey StatefulSet is deployed. To use your own store instead, set `valkey.bundled.enabled=false` and fill in `valkey.external.*` (see "External store" below).

### External store (Dragonfly, Redis, KeyDB)

The server talks to the store over the Redis protocol and runs a few atomic Lua scripts, so any Redis-compatible server works in place of the bundled Valkey: an external Valkey, Redis, KeyDB, or Dragonfly. The chart builds the connection URL from discrete fields, so host, port and db stay in `values.yaml` and only the password lives in a Secret.

```yaml
valkey:
  bundled:
    enabled: false
  external:
    host: dragonfly.dragonfly.svc.cluster.local
    port: 6379
    db: 0
    tls: false
    existingSecret: sealbox-store         # omit for a store with auth disabled
    passwordKey: redis-password
```

Create the Secret out of band (for GitOps, from your secret manager with an `ExternalSecret`), so no password is ever committed:

```bash
kubectl create secret generic sealbox-store --from-literal=redis-password=PASSWORD
```

The chart assembles `redis://:$(password)@host:port/db` (or `rediss://` when `tls` is true, and a `username` prefix for ACL auth) and injects the password through an env var at container start, so the rendered manifest holds no secret.

Two things the store must satisfy:

- **No eviction.** Every sealbox key carries a TTL, so an evicting policy can drop a live secret, a grant or a burn marker. The server reads `CONFIG GET maxmemory-policy` at startup and refuses to run unless it is `noeviction`, the same check it applies to the bundled Valkey. Dragonfly's default is fine; if you run it in cache mode, or any store with an evicting policy, set `valkey.allowEviction=true` to accept it. A store that blocks `CONFIG` only logs a warning, so check the policy yourself there.
- **Lua.** The read-and-decrement and the quota checks are single atomic `EVAL` scripts. Dragonfly, Redis, KeyDB and Valkey all run them. A single instance is the expected setup.

When `networkPolicy.enabled` is true the chart only opens egress to the bundled Valkey, so for an external store add a rule with `networkPolicy.extraEgress` that reaches your store's host and port.

When `tls` is true the server verifies the certificate against the system trust store. For a store (or an S3 endpoint) signed by a private CA, mount the CA bundle with `extraVolumes`/`extraVolumeMounts` and point the server at it with `extraEnv`:

```yaml
extraVolumes:
  - name: store-ca
    secret:
      secretName: store-ca
extraVolumeMounts:
  - name: store-ca
    mountPath: /etc/ssl/store-ca
    readOnly: true
extraEnv:
  - name: SSL_CERT_FILE
    value: /etc/ssl/store-ca/ca.crt
```

Set `valkey.bundled.password` to choose the bundled Valkey password; when empty, it is generated on first install and kept stable across upgrades using the `lookup` Helm function. The server requires that password and its probes authenticate with it. Changing the password on an existing release updates the Secret; restart the Valkey pod so it reloads the new value.

GitOps renderers such as Argo CD and Flux render the chart without cluster access, so `lookup` returns nothing and an empty `valkey.bundled.password` would generate a different password on every sync. In that setup, point `valkey.bundled.existingSecret` at a Secret managed outside the release (with the password under `valkey.bundled.passwordKey`, default `password`), or set `valkey.bundled.password` explicitly. With `existingSecret` the chart renders no Valkey Secret and both pods read that Secret; keep the password URL-safe (for example `openssl rand -hex 24`) because the server receives it inside the Valkey connection URL.

The bundled Valkey runs with `--maxmemory-policy noeviction`, because sealbox sets a TTL on every key: any other policy can drop a live secret, a grant or the marker that keeps a burned id dead. An external Valkey must be configured the same way; the server reads `CONFIG GET maxmemory-policy maxmemory` at startup and refuses to run on another policy unless `valkey.allowEviction=true`. A managed Valkey that blocks `CONFIG` only logs a warning, so check the policy yourself there.

The bundled Valkey also runs with `--maxmemory` set from `valkey.bundled.maxmemory`, 192mb by default, about 75% of the 256Mi memory limit. The headroom covers Valkey overhead and the fork of a background save, and a full server refuses writes instead of being OOM-killed: with persistence off by default, an OOM kill loses every secret, while a refused write answers the uniform 503. One live text secret takes from about 3 KiB of Valkey memory for a short text to about 200 KB for the largest one (64 KiB of text), and new secrets stop at four fifths of `maxmemory` so that counters and grants always have room, so 192mb holds from about 800 of the largest to at least 50,000 short ones. Every client may create 30 an hour, so size it for the texts you expect and for how public the instance is. Raise it only together with `valkey.bundled.resources.limits.memory`, keeping the same ratio; `0` keeps it unlimited, as before.

The rate-limit and quota counters live in this Valkey too, so they are shared by every replica and each counter key carries a TTL: the limits do not grow with `replicas`. A limit check that cannot reach Valkey answers `503`, the same as a store failure, instead of letting the request through.

## Blob store

The server keeps the encrypted files in a blob store. The chart mounts a writable volume at `blob.dir` for the `fs` backend, so the read-only root filesystem still accepts uploads. The volume is an `emptyDir` by default, which loses the files with the pod: enable `blob.fs.persistence` or point `blob.fs.existingClaim` at a PVC to keep them. The `emptyDir` has a size limit (`blob.fs.emptyDirSizeLimit`, 10Gi), so uploads cannot fill the disk of the node.

Keep `config.maxStoredBytes` at about half the volume, as the defaults do (5 GiB of 10Gi). The cap counts a file until its record dies, and the file stays on disk for up to 15 minutes more, until its download grants end and the janitor sweeps. A volume that fills anyway refuses uploads with `503` on a PVC, but on an `emptyDir` the kubelet evicts the pod and the files are lost. The chart refuses a cap above the volume it manages, and the server logs a warning at start when the cap is above the size of the disk it sees. With an existing claim or S3 the chart cannot know the size: set the cap to what the storage may hold.

With `blob.backend=s3` the files go to an S3-compatible bucket and no volume is mounted. The credentials come from `blob.s3.existingSecret`; leave it empty only for an anonymous bucket.

A secret whose blob lives on a volume this instance cannot see is unreadable, so the chart refuses `replicas > 1` with the `fs` backend unless `blob.fs.existingClaim` names a claim every replica shares (`ReadWriteMany`).

```bash
kubectl create secret generic seal-s3 \
  --from-literal=access-key=... --from-literal=secret-key=...
```

## Authentication

Auth is `off` by default: reading a secret never needs a login, and only creating one does. `auth.mode=oidc` and `auth.mode=github` turn on login to create.

The chart never writes an auth secret into a ConfigMap. `auth.existingSecret` holds the base64 session key (at least 32 bytes) and the provider client secret:

```bash
kubectl create secret generic seal-auth \
  --from-literal=session-key="$(head -c 32 /dev/urandom | base64)" \
  --from-literal=oidc-client-secret=...   # or github-client-secret for GitHub
```

`auth.publicURL` is required when auth is on: it is the base of the OAuth redirect URI, so it must match the URL the provider is configured with. The pod reads the Secret at startup, so rotate the values and restart the pod to pick a new one. Set it also when auth is off and the instance is served over https: the server then sends `Strict-Transport-Security: max-age=31536000` on every response (without `includeSubDomains` or `preload`, because the other subdomains belong to the operator).

When `networkPolicy.enabled=true`, the policy allows egress to Valkey and DNS only: add `networkPolicy.extraEgress` rules for the OIDC issuer (discovery and token endpoints) or GitHub.

## Creation networks and rate-limit exemptions

`config.createAllowedCIDRs` restricts creation to a set of networks, e.g. the company office or a VPN range. A client outside them gets `403` and the UI says creation is restricted on this instance. Reading, responding, managing and burning stay open to everyone, so a recipient on a phone outside the office can still open the link. The list combines with `auth.mode`: when both are set, a client must be inside the ranges **and** logged in.

`config.rateLimitExemptCIDRs` lists networks that skip the per-IP creation and read limits, including the hourly upload budget. Use it for the reverse proxy's own address or a shared NAT range, where many clients land on one key. The failed-attempt counters are never exempt, so guessing stays bounded.

`config.rateLimit.uploadBytesPerIPPerHour` caps the declared padded bytes one client may reserve per hour across the secret and request flows. The reservation count limits alone let one client upload up to `config.maxUploadBytes` per reservation as fast as it may create. A reservation that does not fit gets `429` with `Retry-After` before anything is stored; `0` turns the budget off.

`config.maxStoredBytes` is the instance-wide counterpart: one account of bytes, files and envelopes, shared by the secret store and the request store. It bounds what many clients together can fill, where the hourly budget only bounds one. A reservation that would pass it gets the same `429` with `Retry-After`, before anything is stored, and the bytes return when a secret is burned or read for the last time, when a record expires and when a response reservation lapses. `0` turns the cap off.

Both lists use the client address the rate limits use, so `config.trustedProxies` also decides here whether `X-Forwarded-For` counts. Without it every client shares the ingress controller's address, and an allow-list would either refuse everyone or admit everyone.

```yaml
config:
  trustedProxies: ["10.42.0.0/16"]
  createAllowedCIDRs: ["203.0.113.0/24", "2001:db8:1::/48"]
  rateLimitExemptCIDRs: ["10.42.0.0/16"]
```

## Audit log

The content-free audit log (`SEALBOX_AUDIT`, spec §10) is off by default. In Kubernetes `audit.mode=stdout` is the usual choice: the lines ride the container output and need no writable volume.

`audit.mode=file` writes one JSON line per event to a file the process must be able to append to. The chart mounts a writable volume at the log directory; it is an `emptyDir` (lost with the pod) unless `audit.existingClaim` or `audit.persistence.enabled` points at a PVC. File mode is meant for a single replica, because each pod would write its own file, and the chart refuses `replicas > 1` with it.

`audit.recordIP=true` adds the client IP to every event. That is personal data: document the decision before turning it on.

## Branding

`brand.name`, `brand.defaultLang` and `brand.footerLinks` need no volume. `brand.logoKey`, `brand.faviconKey` and `brand.cssKey` name keys inside `brand.existingConfigMap`, which the chart mounts read-only at `/var/lib/sealbox/brand` and passes to the server as `SEALBOX_BRAND_LOGO`, `SEALBOX_BRAND_FAVICON` and `SEALBOX_BRAND_CSS`.

The server reads the files once at startup and rejects one whose content is not png, webp or svg, so a bad file fails the rollout instead of showing a broken image.

## Observability

The metrics Service is enabled by default. Enable `serviceMonitor` when a
Prometheus Operator instance scrapes the release, then enable the optional
dashboard and alerts:

```yaml
serviceMonitor:
  enabled: true
  labels:
    prometheus: main
grafanaDashboard:
  enabled: true
  folder: Operations
prometheusRule:
  enabled: true
  labels:
    prometheus: main
  errorRatioThreshold: 0.05
  latencyP95Threshold: 1
  rateLimitThreshold: 10
```

Configure the Grafana sidecar to watch `grafana_dashboard: "1"`, or change
`grafanaDashboard.label` and `grafanaDashboard.labelValue` to match its
configuration. `grafanaDashboard.namespace` places the ConfigMap in another
namespace and `grafanaDashboard.folder` sets its `grafana_folder` annotation.
The dashboard has datasource, namespace and job variables; it does not pin a
Prometheus datasource UID.

The PrometheusRule alerts on a missing scrape target, a 5xx ratio above its
threshold for 10 minutes, p95 latency above its threshold for 10 minutes, and
a 429 response-rate spike. Alert expressions select the release's metrics
Service and namespace. Metric labels contain only route patterns, methods,
status classes/codes and audit event types/outcomes, never secret ids, tokens
or client IPs.

### Alert runbooks

#### SealboxTargetDown

Check the sealbox pods and metrics Service, then confirm the ServiceMonitor
matches the Service labels and that Prometheus can reach port `9090`. If
`networkPolicy.enabled=true`, allow the Prometheus namespace through
`networkPolicy.metricsNamespace`.

#### SealboxHighErrorRatio

Use the request panels to find the route and status class driving the 5xx
ratio, then inspect the server logs for that route. Check Valkey and blob
storage health. If the increase started with a rollout, roll back or fix that
release before changing traffic limits.

#### SealboxHighLatency

Compare p50, p95 and p99 by route to identify the slow operation. Check
process CPU, RSS, Go GC and the latency of Valkey or blob storage. Increase
resources or scale replicas only after confirming that shared storage is
available to every replica.

#### SealboxRateLimitSpike

Use the 429 panel to identify the affected route and determine whether the
traffic is expected. Verify that `config.trustedProxies` includes the reverse
proxy ranges; otherwise clients can share one rate-limit bucket. Tune the
relevant `config.rateLimit` value only for confirmed legitimate traffic.

## Security

- Runs as user 65532 (nonroot)
- `readOnlyRootFilesystem: true`
- Drops all capabilities
- `allowPrivilegeEscalation: false`
- seccomp RuntimeDefault
- `automountServiceAccountToken: false`