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

## Releases

Versions come from Conventional Commits: releaser-pleaser opens a release PR (`chore(main):
release vX.Y.Z`) with the changelog, and merging it is the release (tag plus GitHub release).
Nobody bumps a version or pushes a tag by hand.

Container images are built with [ko](https://github.com/ko-build/ko) and published at
`ghcr.io/crstian19/sealbox` (multi-arch, amd64 and arm64): the version tag on a release and
`main` plus `sha-<commit>` on every push to `main`.

### Run locally with Docker Compose

```bash
docker compose up --build
```

The app answers on `http://localhost:8080`. The Dockerfile exists only for local development;
release images come from ko (`.ko.yaml`).

## License

[AGPL-3.0](LICENSE). You can run sealbox for free, internally or publicly, and brand it as you like.
If you modify the code and offer it to others over a network, you must publish your changes under the
same license.
