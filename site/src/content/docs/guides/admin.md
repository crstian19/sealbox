---
title: Take down a link
description: Burn a reported secret by its id, without its key.
---

Someone reports an abusive link and you need it gone. You don't have the key, and
you shouldn't need it. The server binary burns a secret or a request by its id
alone, using the same environment the server runs with (the same
`SEALBOX_VALKEY_URL` and blob settings):

```bash
sealbox admin burn <id-or-link>
```

It needs `SEALBOX_VALKEY_URL`. Without it the binary won't guess, because the
in-memory store only exists inside the running server process.

On Kubernetes, run it inside the server deployment. The ko release image puts the
binary at `/ko-app/sealbox`:

```bash
kubectl exec -n <namespace> deploy/sealbox -- /ko-app/sealbox admin burn <id-or-link>
```

With the local Compose file, the Dockerfile image uses `/sealbox`:

```bash
docker compose exec sealbox /sealbox admin burn <id-or-link>
```

## What it accepts

Pass a raw 22-character id, or a link to the secret, request, private request, or
manage page. You don't need the `#fragment` (the key), so ask reporters for the
link without it, or just for the id. If a fragment comes along anyway, it's
dropped before parsing and never printed.

## What it does

It deletes the record, its grants, and its tombstones in one atomic step, returns
the reserved bytes to the account, and removes the blobs.

| Result | Output | Exit |
|---|---|---|
| A well-formed id that doesn't exist | `not found` | 0 |
| Already burned | `burned` | 0 |
| Burned, but a blob couldn't be removed | a note saying the next sweep will get it | 1 |
| A malformed id or link | a usage error on stderr, with no `not found` | 2 |

It opens no HTTP endpoint, needs no token, lists no ids, and never logs the id.

:::note
This isn't the terminal client's `burn`. That one burns a single secret through
the API with its manage link. `admin burn` is for an operator who has a report
but not the key.
:::
