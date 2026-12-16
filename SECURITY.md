# Security policy

sealbox encrypts secrets in the browser and the server stores only ciphertext. If you find a way to
read plaintext, read a secret without spending a view, bypass the one-time or expiry guarantees, or
otherwise weaken these properties, we want to hear about it.

## Reporting a vulnerability

Please report privately, not in a public issue:

- Use GitHub's **Report a vulnerability** button under the repository's **Security** tab
  (private vulnerability reporting). This keeps the report and the fix private until a patch ships.

Include what you need to reproduce it: affected version or commit, the request or input, and what an
attacker gains. A proof of concept helps. We aim to acknowledge a report within a few days.

Please do not run denial-of-service or load tests against a deployment you do not own, and do not
access or alter data that is not yours.

## Scope and status

- The cryptographic primitives are standard (HKDF-SHA256, AES-256-GCM, Argon2id, and HPKE with
  X-Wing for the request flow). **The protocol that composes them is our own and has not had an
  external audit.** Review of the key schedule, the envelope and AAD, the chunked file format and
  the request flow is especially welcome.
- The protocol is described in the spec that ships with the project.
- Reports about a self-hosted instance that a third party operates should go to that operator; this
  policy covers the code in this repository.
