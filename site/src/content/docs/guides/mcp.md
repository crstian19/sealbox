---
title: AI agents and MCP
description: Let an agent create, request, and read secrets safely, with a stable contract.
---

Agents are the main callers of `sealbox-cli`, so its interface is a contract,
not a convenience. Every command takes `--json`, prints exactly one object on
stdout, and exits with a stable code.

## The JSON contract

```json
{"ok": true, "result": {"link": "https://…/s/<id>#1.<key>", "expires_at": "2026-01-01T00:00:00Z", "views": 1}}
{"ok": false, "error": {"code": "not_found", "exit": 5, "message": "not found: the link is wrong, it expired, or it was already used"}}
```

Exit codes don't change. New codes and fields get added over time, but nothing is
ever renamed or repurposed:

| Exit | Meaning | `error.code` |
|---|---|---|
| 0 | success | none |
| 1 | any other failure | `error`, `unreachable` |
| 2 | the caller can fix it | `usage`, `invalid_link`, `no_prompt` |
| 5 | the uniform not found: wrong link, key, or password, expired, burned, or already used | `not_found` |
| 6 | refused | `key_mismatch`, `plain_http`, `login_required`, `wrong_host`, `refused` |
| 7 | rate limited, with `retry_after` seconds in the error | `rate_limited` |

Two rules keep an agent from hanging or leaking:

- **Passwords never come from a flag value or the environment.** Use
  `--password-file` (mode `0600`), or let the command prompt. Under `--json` it
  won't prompt at all. A needed password with no `--password-file` fails with
  `no_prompt` (exit 2) instead of waiting for a human who isn't there.
- **Nothing is interactive.** There are no confirmations, and a group command
  with no subcommand just exits 2.

## MCP server

`sealbox-cli mcp` speaks the [Model Context Protocol](https://modelcontextprotocol.io)
over stdin and stdout, so an MCP client can call sealbox as a set of tools. You
pin the server URL for the session, and a link that points somewhere else gets
refused.

```json
{
  "mcpServers": {
    "sealbox": {
      "command": "sealbox-cli",
      "args": ["mcp", "--server", "https://sealbox.example"]
    }
  }
}
```

The default tools are `share_secret`, `create_request`, `respond_request`,
`secret_status`, and `burn_secret`. None of them put secret content into the
model's context.

## Reading secrets (opt-in)

Two tools do put a secret into the model's context, and therefore into the
provider's logs: `open_secret` and `read_answer`. They stay off unless you start
the server with `--allow-read`:

```json
"args": ["mcp", "--server", "https://sealbox.example", "--allow-read"]
```

Reading burns a view, and a secret that has passed through a model's context
can't be burned back out of it. Turn these on only when you actually want the
model to read secrets.

## Use a secret without reading it

Start the server with `--files-dir DIR` and two write-only tools show up:
`save_answer` and `save_secret`. They open a secret once and write it to
`DIR/name`, handing back only the `path` and `bytes`, never the content:

```json
"args": ["mcp", "--server", "https://sealbox.example", "--files-dir", "/run/user/1000/sealbox-files"]
```

`DIR` has to be a dedicated private directory (`chmod 700`), never your home or a
repository. Every write goes through an `os.Root`. Absolute names, `..`, and
symlinks that leave `DIR` are refused, and files are created `0600` with
`O_EXCL`.

So a model that needs a credential can work like this:

1. Call `create_request`. Send only the public link to the person who has the
   credential, and keep the private link.
2. They paste the secret into the public link.
3. `save_answer(private_link, name)` writes the text into `DIR` and returns just
   the path.
4. The model points its own tools at that file, as a credentials file or an env
   file, without the secret ever showing up in the conversation.
5. The model deletes the file when it's done.
