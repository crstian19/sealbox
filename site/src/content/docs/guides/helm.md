---
title: Deploy with Helm
description: Run sealbox on Kubernetes with the bundled Helm chart.
---

sealbox ships its own Helm chart. It deploys the server and, unless you point it
at your own Valkey, a bundled Valkey StatefulSet for storage.

## Before you start

You'll need:

- Helm 3.8 or newer
- Kubernetes 1.26 or newer
- A Valkey instance, or the bundled one (on by default)

## Install

```bash
helm install sealbox charts/sealbox
```

The image defaults to `ghcr.io/crstian19/sealbox` at the chart's `appVersion`.
Pin a digest with `image.digest` when you want a release that can't move under
you.

## Common values

Set things through chart values rather than raw environment variables. These are
the ones you'll reach for first:

| Key | Default | What it does |
|---|---|---|
| `replicas` | `1` | Number of server replicas. |
| `config.maxFiles` | `10` | Declared files per secret. `0` means text only. |
| `config.maxStoredBytes` | `5368709120` | Global byte cap for the store. Keep it near half the blob volume. |
| `blob.backend` | `fs` | Blob store: `fs` or `s3`. |
| `auth.mode` | `off` | Login to create: `off`, `oidc`, or `github`. |
| `auth.publicURL` | `""` | Public `https` URL, required once login is on. |
| `audit.mode` | `off` | Audit log: `off`, `stdout`, or `file`. |

Login and S3 secrets go through `auth.existingSecret` and the S3 blob values,
never inline. The full table lives in
[`charts/sealbox/README.md`](https://github.com/crstian19/sealbox/blob/main/charts/sealbox/README.md),
and every setting's meaning is in the [configuration reference](/reference/configuration/).

## Scaling

sealbox keeps no local state, so replicas scale freely as long as they share one
Valkey and one blob store. If a secret's files sit on a volume a given replica
can't reach, that replica can't serve them. So once you run more than one replica
with file attachments, put the blobs on S3 (or a shared volume both replicas can
see).
