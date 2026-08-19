# mcp-telegram hardened fork

Локальный read-only MCP-сервер на Go для Telegram User API (MTProto).

## Architecture

- `cmd/mcp-telegram/main.go` — точка входа
- `internal/config` — YAML-конфиг
- `internal/acl` — fail-closed ACL по numeric peer ID и явным Telegram folders
- `internal/telegram` — долгоживущий Telegram-клиент, peer resolution через peers.Manager
- `internal/tools` — только tg_dialogs, tg_history и tg_search
- `internal/ratelimit` — глобальный rate limiter

## Verification Commands

After making code changes, run:

```bash
# Build
go build ./...

# Test
go test ./...

# Vet
go vet ./...
```

Write-операции и media transfer нельзя добавлять без отдельного security review.
