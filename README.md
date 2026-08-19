# mcp-telegram hardened read-only fork

A local stdio MCP server for reading a narrowly selected set of Telegram chats through the Telegram User API (MTProto).

This fork is based on upstream commit `93156564670166bdd9ea4d356499bcfc7f0a6ebe` and intentionally removes every write-capable and media-transfer tool. It pins `github.com/gotd/td` to `v0.145.1`.

## Exposed tools

Only these tools are registered:

| Tool | Operation |
|---|---|
| `tg_dialogs` | List dialogs allowed by the ACL |
| `tg_history` | Read text history and non-downloadable media labels |
| `tg_search` | Search text inside one allowed chat |

The source files for send, forward, draft, mark-read, account-info, media upload, and media download were removed. Telegram text, names, and titles returned to MCP are wrapped in an explicit untrusted-content fence; embedded fence markers are neutralized.

## Security model

- Default deny: no peer is accessible without a resolved ACL rule.
- Numeric identities only: `user:ID`, `chat:ID`, and `channel:ID`. Usernames and phone numbers are rejected.
- Telegram folders are resolved to an immutable startup snapshot. Restart the server after changing a folder.
- Folder ACLs accept only peers explicitly present in a folder's pinned/include lists. Folders using dynamic categories such as all contacts, bots, groups, or channels are rejected fail-closed.
- Folder exclusions are subtracted from the allowlist.
- Missing and empty configured folders prevent startup.
- Config is parsed strictly: unknown fields, removed media settings, and permissions other than `read` are rejected.
- The config file must be `0600` or stricter and its directory `0700` or stricter. Symlinked config/session files are rejected.
- The session directory and file are tightened to `0700` and `0600`.
- MCP uses local stdio. Project code contains no telemetry, webhook, analytics, or general HTTP client.

The unavoidable outbound connection is MTProto traffic to Telegram. MCP clients can receive the Telegram content returned by tools; their own storage and provider policies remain outside this server's boundary.

## Build from the reviewed source

Prerequisites: Go 1.26+, a Telegram account, and credentials from [my.telegram.org](https://my.telegram.org).

```bash
git clone https://github.com/cicwak/mcp-telegram.git
cd mcp-telegram
git checkout <reviewed-commit-sha>
go mod verify
go test ./...
CGO_ENABLED=0 go build -trimpath -buildvcs=true -o mcp-telegram ./cmd/mcp-telegram
shasum -a 256 mcp-telegram
```

Do not use an installer that downloads an unverified release binary. Build the reviewed commit locally and compare the saved SHA-256 checksum before use.

## Configure

Create a dedicated directory and private config:

```bash
install -d -m 0700 ~/.config/mcp-telegram
install -m 0600 config.example.yaml ~/.config/mcp-telegram/config.yaml
```

Edit the local file:

```yaml
telegram:
  app_id: ${TG_APP_ID}
  api_hash: ${TG_API_HASH}
  session_path: ~/.config/mcp-telegram/session.json

acl:
  # Set after running the `folders` command below.
  folder_ids: [2]

  # Optional numeric additions outside the folder.
  chats:
    - match: "channel:2225853048"
      permissions: [read]

limits:
  max_messages_per_request: 50
  max_dialogs_per_request: 100
  rate:
    requests_per_second: 2.0
    burst: 3

logging:
  level: info
  file: ""
```

Environment variables in `${...}` syntax are expanded when the config is loaded. Avoid putting credentials in command-line arguments.

## Authenticate and choose a folder

Run authentication in a private local terminal:

```bash
export TG_APP_ID=12345
export TG_API_HASH='your_api_hash'
mcp-telegram auth --config ~/.config/mcp-telegram/config.yaml
```

List folder IDs after authentication:

```bash
mcp-telegram folders --config ~/.config/mcp-telegram/config.yaml
```

The command prints JSON objects with `ID`, title, explicit peer count, and whether the folder is dynamic. Put the chosen numeric `ID` in `acl.folder_ids`. A dynamic folder is shown for diagnosis but cannot be used as an ACL. Create a Telegram folder containing only explicitly included chats if needed.

## MCP client configuration

```json
{
  "mcpServers": {
    "telegram-readonly": {
      "command": "/absolute/path/to/mcp-telegram",
      "args": ["serve", "--config", "/absolute/path/to/config.yaml"],
      "env": {
        "TG_APP_ID": "12345",
        "TG_API_HASH": "your_api_hash"
      }
    }
  }
}
```

The server refuses to start if folder resolution or ACL validation fails.

## License

[MIT](LICENSE)
