---
title: Quickstart
description: Run sealbox locally with Docker Compose in under a minute.
---

Docker Compose runs the server and a Valkey together, the quickest way to try
sealbox locally.

## Run it

Write a random Valkey password into a gitignored `.env`, then start the stack:

```bash
umask 077
password="$(openssl rand -hex 24)"
printf 'VALKEY_PASSWORD=%s\nSEALBOX_VALKEY_URL=redis://:%s@valkey:6379/0\n' \
  "$password" "$password" > .env
docker compose up --build
```

Use a URL-safe password like the hex above, since it goes into the connection
URL. Both services run read-only, drop all capabilities, set
`no-new-privileges`, and keep temp files on tmpfs.

The app answers on `http://localhost:8080`. Paste a secret and share the link.
The first person to open it sees it; then it is gone.

:::note
The Dockerfile is for local development only. Release images are built with
[ko](https://github.com/ko-build/ko) and published at
`ghcr.io/crstian19/sealbox` (multi-arch amd64 + arm64).
:::

## Next steps

- [Deploy with Helm](/guides/helm/) for Kubernetes.
- [Configuration](/reference/configuration/) for every environment variable.
- [Terminal client](/guides/cli/) to share from the shell.
