---
title: Quickstart
description: Run sealbox locally with Docker Compose in under a minute.
---

The fastest way to run sealbox is Docker Compose. One command brings up the
server and its Valkey, and you're sharing secrets on `localhost:8080`.

## Run it

First drop a random Valkey password into a gitignored `.env`, then start the
stack:

```bash
umask 077
password="$(openssl rand -hex 24)"
printf 'VALKEY_PASSWORD=%s\nSEALBOX_VALKEY_URL=redis://:%s@valkey:6379/0\n' \
  "$password" "$password" > .env
docker compose up --build
```

Pick a URL-safe password like the hex above, since it goes straight into the
connection URL. Both services run read-only, drop every capability, set
`no-new-privileges`, and keep their temp files on tmpfs.

Now open `http://localhost:8080`, paste a secret, and share the link. The first
person to open it sees it. After that, it's gone.

:::note
That Dockerfile is only for local development. Real deployments pull the image
built with [ko](https://github.com/ko-build/ko) and published at
`ghcr.io/crstian19/sealbox` (multi-arch, amd64 and arm64).
:::

## Next steps

- [Deploy with Helm](/guides/helm/) when you're ready for Kubernetes.
- [Configuration](/reference/configuration/) for every environment variable.
- [Terminal client](/guides/cli/) to share straight from the shell.
