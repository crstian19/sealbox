---
title: Quickstart
description: Run sealbox locally with Docker Compose in under a minute.
---

The fastest way to try sealbox is Docker Compose: the server plus a Valkey for
storage.

## Run it

```yaml
# compose.yaml
services:
  sealbox:
    image: ghcr.io/crstian19/sealbox:latest
    ports:
      - "8080:8080"
    environment:
      SEALBOX_VALKEY_URL: redis://valkey:6379
      SEALBOX_PUBLIC_URL: http://localhost:8080
    depends_on:
      - valkey
  valkey:
    image: valkey/valkey:8-alpine
```

```sh
docker compose up
```

Open `http://localhost:8080`, paste a secret, and share the link. The first
person to open it sees it — after that, it is gone.

## Next steps

- Tune the server with the [configuration reference](/reference/security/).
- Drive it from the terminal or an agent via the [API](/api/).
