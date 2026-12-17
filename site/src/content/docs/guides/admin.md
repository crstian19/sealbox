---
title: Take down a link
description: Burn a reported secret by its id, without its key.
---

An operator who receives a report can burn a secret or a request by its id
**without its key**, using the server binary with the server environment (the
same `SEALBOX_VALKEY_URL` and blob settings):

```bash
sealbox admin burn <id-or-link>
```

The command needs `SEALBOX_VALKEY_URL`: without it the binary refuses to guess,
because the in-memory store belongs to the running server process.

In Kubernetes, run it inside the server deployment (the ko release image puts the
binary at `/ko-app/sealbox`):

```bash
kubectl exec -n <namespace> deploy/sealbox -- /ko-app/sealbox admin burn <id-or-link>
```

With the local Compose file (the Dockerfile image uses `/sealbox`):

```bash
docker compose exec sealbox /sealbox admin burn <id-or-link>
```

## What it accepts

The argument is a raw 22-character id or a link to the secret, request, private
request or manage page. The `#fragment` (the key) is **not** needed: ask
reporters for the link without it, or just the id. A pasted fragment is dropped
before parsing and never printed.

## What it does

It deletes the record, its grants and tombstones atomically, returns the
reserved bytes to the account, and removes the blobs.

| Result | Output | Exit |
|---|---|---|
| Well-formed id that does not exist | `not found` | 0 |
| Already burned | `burned` | 0 |
| Burned, but blob cleanup failed | message, and the files are removed on the next sweep | 1 |
| Malformed id or link | usage error on stderr, no `not found` | 2 |

It opens no HTTP endpoint, needs no token, lists no ids and never logs the id.

:::note
The terminal client's `burn` is separate: it burns one secret through the API
with its manage link. `admin burn` is for an operator without the key.
:::
