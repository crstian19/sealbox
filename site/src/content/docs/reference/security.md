---
title: Security model
description: How sealbox encrypts secrets, and why the server never sees them.
---

Everything is encrypted in your browser before it reaches the server. What the
server actually stores is an opaque envelope plus the little bit of metadata it
needs to enforce the one-time rule. It never sees your plaintext, and it never
sees the key.

## The building blocks

sealbox doesn't invent its own ciphers. It leans on standard, well-reviewed
pieces:

- **AES-256-GCM** for the secret envelope.
- **HKDF-SHA256** to derive keys.
- **Argon2id** when a secret is protected with a passphrase.
- **HPKE X-Wing** (ML-KEM-768 + X25519) for the hybrid, post-quantum key path.

What is ours is the protocol that wires these together, and it hasn't had an
outside audit yet.
[`SECURITY.md`](https://github.com/crstian19/sealbox/blob/main/SECURITY.md) says
so plainly, and tells you how to report anything you find.

## The one-time guarantee

The view gets spent in the very same atomic step that releases the bytes, so
there's no gap to race. A read token can open a secret. Only the manage token can
delete it. There's no path where a reader both sees the secret and leaves it
openable for the next person.
