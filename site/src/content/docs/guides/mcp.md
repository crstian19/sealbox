---
title: AI agents and MCP
description: Let an agent create, request and read secrets safely, with a stable contract.
---

Agents are the main callers of `sealbox-cli`, so the interface is a contract:
every command takes `--json`, prints exactly one object on stdout, and exits
with a stable code.

## The JSON contract

```json
{"ok": true, "result": {"link": "https://…/s/<id>#1.<key>", "expires_at": "2026-01-01T00:00:00Z", "views": 1}}
{"ok": false, "error": {"code": "not_found", "exit": 5, "message": "not found: the link is wrong, it expired, or it was already used"}}
```

Exit codes are stable. Codes and fields are added, never renamed or repurposed:

| Exit | Meaning | `error.code` |
|---|---|---|
| 0 | success | — |
| 1 | any other failure | `error`, `unreachable` |
| 2 | the caller can fix it | `usage`, `invalid_link`, `no_prompt` |
| 5 | uniform not found: wrong link/key/password, expired, burned, already used | `not_found` |
| 6 | refused | `key_mismatch`, `plain_http`, `login_required`, `wrong_host`, `refused` |
| 7 | rate limited (`retry_after` seconds in the error) | `rate_limited` |

Two rules keep an agent from hanging or leaking:

- **Passwords never come from a flag value or the environment.** Use
  `--password-file` (mode `0600`) or let the command prompt. With `--json` it
  never prompts. A needed password without `--password-file` fails with
  `no_prompt` (exit 2).
- **Nothing is interactive.** There are no confirmations, and a group command
  without a subcommand exits 2.

## MCP server

`sealbox-cli mcp` speaks the [Model Context Protocol](https://modelcontextprotocol.io)
on stdin/stdout, so an MCP client can call sealbox as tools. The server URL is
fixed for the session. A link that names another host is refused.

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

Default tools: `share_secret`, `create_request`, `respond_request`,
`secret_status` and `burn_secret`. None of them put secret content into the
model's context.

## Reading secrets (opt-in)

Two tools put a secret **into the model's context and the provider's logs**:
`open_secret` and `read_answer`. They are off by default and only appear with
`--allow-read`:

```json
"args": ["mcp", "--server", "https://sealbox.example", "--allow-read"]
```

Reading burns a view, and a secret that passed through a model's context cannot
be burned again. Enable them only when the operator wants the model to read.

## Use a secret without reading it

With `--files-dir DIR`, two write-only tools appear: `save_answer` and
`save_secret`. They open the secret once and write it to `DIR/name`, returning
only `path` and `bytes`, never the content:

```json
"args": ["mcp", "--server", "https://sealbox.example", "--files-dir", "/run/user/1000/sealbox-files"]
```

`DIR` must be a dedicated private directory (`chmod 700`), **never your home or a
repository**. Every access goes through an `os.Root`. Absolute names, `..` and
symlinks that leave `DIR` are refused. Files are created `0600` with `O_EXCL`.

The recommended flow for a model that needs a credential:

1. Call `create_request`. Send only the public link to the human who has the
   credential, and keep the private link.
2. The human answers through the public link.
3. `save_answer(private_link, name)` writes the text into `DIR` and returns only
   the path.
4. The model uses the file with its own tools, without its content entering the
   conversation.
5. The model deletes the file when done.
