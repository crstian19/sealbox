# Contributing

Thanks for wanting to help. External pull requests are welcome.

## Getting set up

sealbox uses [mise](https://mise.jdx.dev) for its toolchain and
[lefthook](https://lefthook.dev) for git hooks. One command installs both:

```sh
just setup
```

Then the usual loop:

```sh
just lint    # golangci-lint
just test    # go test -race ./...
just build
```

The web UI is a SvelteKit app under `web/`, and the server embeds the built UI,
so `just build` builds the web first.

## Making a change

- Work on a branch and open a pull request. CI has to pass.
- Use [Conventional Commits](https://www.conventionalcommits.org) in English,
  with a scope, like `feat(api):`, `fix(crypto):`, or `docs:`.
- Every change ships with tests. A bug fix ships with a test that fails against
  the old code.
- Keep it simple. The server stores ciphertext and counts views, and it should
  stay about that small.

## Crypto, the API, and storage

These are the sharp edges. The protocol spec is kept private before 1.0, so if
you want to change an envelope format, the key schedule, or an API contract,
**open an issue first** so we can talk it through. A pull request that quietly
changes the wire format will be sent back.

## Reporting a vulnerability

Please do not open a public issue for a security problem.
[SECURITY.md](SECURITY.md) explains how to report one privately.

## Docs

User-facing docs live in `site/` and render at
[docs.sealbox.fyi](https://docs.sealbox.fyi). The configuration reference at
`site/src/content/docs/reference/configuration.md` is the single source of truth
for environment variables, and a test keeps it in sync with the code.
