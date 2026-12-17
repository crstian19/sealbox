---
title: Terminal client
description: Share and read secrets from the shell with sealbox-cli.
---

`sealbox-cli` is a second client, written in Go, that talks to any sealbox
server. The browser has to trust the JavaScript the server sends it. The CLI
doesn't. It derives every key on your own machine and never takes the server's
word for anything.

## Usage

```sh
sealbox-cli share --server https://sealbox.example --expiry 24h < secret.txt  # prints the link
sealbox-cli open "$link" > secret.txt                                       # reads it once
sealbox-cli open "$link" --output secret.txt                                # or write to a new 0600 file
sealbox-cli share --file report.pdf --file keys.zip --text "a note"         # send files, with a note
sealbox-cli open "$link" --output-dir ~/received                            # save the files and the note
sealbox-cli request --server https://sealbox.example                         # a public link to send
sealbox-cli respond "$public_link" < answer.txt                              # answer it
sealbox-cli answer "$private_link"                                           # read the answer
sealbox-cli status "$manage_link"                                            # state, views, timestamps
sealbox-cli burn "$manage_link"                                              # burn it early
```

`--expiry` and `--ttl` take a Go duration like `24h`, or whole days like `3d` or
`7d`. Anything meant for a pipe (the secret text, the links) goes to stdout.
Labels, prompts, and errors go to stderr, so a pipe stays clean.

A password gets mixed into the key before anything is uploaded. A wrong password
is just a wrong read token, so a bad guess reads nothing and never burns the
secret.

## Files

`share --file PATH` and `respond --file PATH` stream regular files one encrypted
chunk at a time (repeat `--file` for more). `open --output-dir DIR` and
`answer --output-dir DIR` save them again on the other end.

A few things worth knowing:

- The recipient sees the base name and the size, never the path.
- `DIR` has to exist and must not be writable by group or others. Nothing gets
  overwritten. A name that's already taken gets a number, like `report (1).pdf`,
  and every file lands as mode `0600`.
- A file only gets its real name once its last byte checks out. Until then it's a
  hidden `.sealbox-*.partial`, which is all a killed transfer leaves behind.

## Install

The release archives are static binaries (`CGO_ENABLED=0`), so they run anywhere
with no runtime to install:

```sh
version=1.2.3   # the release tag without the "v"
base=https://github.com/crstian19/sealbox/releases/download/v${version}
curl -fsSLO "$base/sealbox-cli_${version}_linux_amd64.tar.gz"   # or darwin_arm64, windows_amd64.zip
curl -fsSLO "$base/checksums.txt"
sha256sum --ignore-missing -c checksums.txt                     # shasum -a 256 -c on macOS
tar -xzf "sealbox-cli_${version}_linux_amd64.tar.gz" sealbox-cli
./sealbox-cli --version
```

Or, if you have a Go toolchain:

```sh
go install github.com/crstian19/sealbox/cmd/sealbox-cli@latest
```

Agents are the main callers of `sealbox-cli`. Head over to
[AI agents and MCP](/guides/mcp/) for the `--json` contract and the MCP server.
