# mcp-telegram hardened fork

Локальный read-only MCP-сервер на Go для Telegram User API (MTProto).

## Architecture

- `cmd/mcp-telegram/main.go` — точка входа
- `internal/config` — YAML-конфиг
- `internal/acl` — fail-closed ACL по numeric peer ID и явным Telegram folders
- `internal/telegram` — долгоживущий Telegram-клиент, peer resolution через peers.Manager
- `internal/tools` — Telegram read-only tools; media retrieval is opt-in and local disk writes are separately gated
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

Telegram write-операции нельзя добавлять без отдельного security review. Локальная запись media обязана оставаться allowlisted, no-overwrite и bounded.
