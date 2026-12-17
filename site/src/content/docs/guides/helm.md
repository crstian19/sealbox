---
title: Deploy with Helm
description: Run sealbox on Kubernetes with the bundled Helm chart.
---

sealbox ships a Helm chart. It deploys the server and, by default, a bundled
Valkey StatefulSet for storage.

## Prerequisites

- Helm 3.8+
- Kubernetes 1.26+
- A Valkey instance, or the bundled one (enabled by default)

## Install

```bash
helm install sealbox charts/sealbox
```

The image defaults to `ghcr.io/crstian19/sealbox` at the chart's `appVersion`.
Pin a digest with `image.digest` to make a release immutable.

## Common values

Configure through chart values rather than raw environment variables. A few of
the most used keys:

| Key | Default | What it does |
|---|---|---|
| `replicas` | `1` | Number of server replicas. |
| `config.maxFiles` | `10` | Declared files per secret; `0` means text only. |
| `config.maxStoredBytes` | `5368709120` | Global byte cap for the store; keep it near half the blob volume. |
| `blob.backend` | `fs` | Blob store: `fs` or `s3`. |
| `auth.mode` | `off` | Login to create: `off`, `oidc` or `github`. |
| `auth.publicURL` | `""` | Public `https` URL (required when login is on). |
| `audit.mode` | `off` | Audit log: `off`, `stdout` or `file`. |

Login and S3 secrets go through `auth.existingSecret` and the S3 blob values —
never inline. See the full table in
[`charts/sealbox/README.md`](https://github.com/crstian19/sealbox/blob/main/charts/sealbox/README.md)
and the meaning of each setting in the [configuration reference](/reference/configuration/).

## Scaling

Keep no local state: point every replica at the same Valkey and the same blob
store. A secret whose files live on a volume a replica cannot see is unreadable,
so use S3 (or a shared volume) when you run more than one replica with file
attachments.
