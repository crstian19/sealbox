---
title: Security model
description: How sealbox encrypts secrets and why the server never sees them.
---

sealbox encrypts every secret in the browser before it reaches the server. The
server stores an opaque envelope and the metadata it needs to enforce the
one-time rule — never the plaintext, never the key.

## Primitives

sealbox composes standard, audited primitives rather than inventing ciphers:

- **AES-256-GCM** for the secret envelope.
- **HKDF-SHA256** to derive keys.
- **Argon2id** when a secret is protected by a passphrase.
- **HPKE X-Wing** (ML-KEM-768 + X25519) for the hybrid, post-quantum key path.

The protocol that binds these together is sealbox's own, and has not had an
external audit yet — see `SECURITY.md` in the repository.

## The one-time guarantee

The view is spent in the same atomic step that releases the bytes. A read token
can open a secret; only the manage token can delete it. There is no path where a
reader both sees the secret and leaves it openable again.
