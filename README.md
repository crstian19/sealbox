# sealbox

Self-hosted, open-source one-time secret sharing. Text and files are encrypted in your browser; the
server only stores ciphertext and burns it after the last view. A "request a secret" flow uses
post-quantum hybrid encryption (X-Wing: ML-KEM-768 + X25519).

> **Status: design phase.** Nothing runs yet. See [the design notes](the design notes).

- Zero knowledge: keys live in the URL fragment and never reach the server.
- Branding (name, logo, colours, custom CSS) is part of the core, not a paid tier.
- One Go binary with the web UI embedded; Valkey/Redis for secrets, S3 or disk for files.
- Container image and Helm chart.

## Docs

- [Plan and phases](the design notes)
- [Protocol and storage spec](the protocol spec)
- [Threat model](the design notes)

## License

[AGPL-3.0](LICENSE). You can run sealbox for free, internally or publicly, and brand it as you like.
If you modify the code and offer it to others over a network, you must publish your changes under the
same license.
