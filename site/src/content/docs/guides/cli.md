---
title: Terminal client
description: Share and read secrets from the shell with sealbox-cli.
---

`sealbox-cli` is a second client, in Go, that talks to any sealbox server.
Unlike the browser, which must trust the JavaScript it loads, it derives every
key locally and never trusts what the server sends.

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

`--expiry` and `--ttl` accept a Go duration such as `24h`, or whole days such as
`3d` or `7d`. The secret text and the links meant for piping go to stdout.
Labels, prompts and errors go to stderr.

A password is mixed into the key before anything is uploaded, so a wrong one is
simply a wrong read token and does not burn the secret.

## Files

`share --file PATH` and `respond --file PATH` (repeat for more files) stream
regular files one encrypted chunk at a time. `open --output-dir DIR` and
`answer --output-dir DIR` save them again.

- The recipient sees the base name and the size, never the path.
- `DIR` must exist and must not be writable by group or others. Nothing is
  overwritten. A taken name gets a number, for example `report (1).pdf`. All
  files are mode `0600`.
- A file gets its final name only after its last byte is verified. Until then it
  is a hidden `.sealbox-*.partial`.

## Install

The release archives are static binaries (`CGO_ENABLED=0`), so they run anywhere
with no runtime:

```sh
version=1.2.3   # the release tag without the "v"
base=https://github.com/crstian19/sealbox/releases/download/v${version}
curl -fsSLO "$base/sealbox-cli_${version}_linux_amd64.tar.gz"   # or darwin_arm64, windows_amd64.zip
curl -fsSLO "$base/checksums.txt"
sha256sum --ignore-missing -c checksums.txt                     # shasum -a 256 -c on macOS
tar -xzf "sealbox-cli_${version}_linux_amd64.tar.gz" sealbox-cli
./sealbox-cli --version
```

With a Go toolchain:

```sh
go install github.com/crstian19/sealbox/cmd/sealbox-cli@latest
```

Agents are the main callers of `sealbox-cli`. See [AI agents and MCP](/guides/mcp/)
for the `--json` contract and the MCP server.
