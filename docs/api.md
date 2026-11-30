# API Reference

Herald exposes a JSON HTTP API on port `8765`. All endpoints except `/ping`, `GET /v1/health`, and `GET /v1/stats` require:

```
Authorization: Bearer <HERALD_API_TOKEN>
```

### Scoped API keys

`HERALD_API_TOKEN` is a full-access key (it appears as `admin` in logs and the audit log).
Apps that only need a few secrets get a **scoped key** instead, listed in a YAML file that
`HERALD_KEYS_FILE` points at (or under `keys:` in `HERALD_CONFIG`). The file holds each
token's SHA-256, never the token, so it isn't secret:

```yaml
keys:
  - name: grocassist
    token_sha256: 3f1c…            # sha256 of the token; `herald new-key` makes both
    allow_refs:
      - op://HomeLab/Tesco/token   # a field; op://HomeLab/Tesco/ = the whole item; op://HomeLab/ = the vault
    stacks: [grocassist]           # optional; defaults to a stack named after the key
    can: [materialize]             # materialize | provision | rotate | admin
```

| Request | Needs |
|---|---|
| `POST /v1/materialize/env` | `materialize`; the stack in `stacks`; **every** `op://` ref inside an `allow_refs` prefix (one ref outside refuses the whole request, before anything is resolved); `out_path` only with `admin` |
| `POST /v1/provision` | `provision`; every field `op://vault/item/field` allowed |
| `POST /v1/rotate/{vault}/{itemID}` | `rotate`; a prefix covering the whole item (`op://vault/item/` or the vault) |
| `POST /v1/rotate/{itemID}`, `/v1/audit`, `/v1/inventory*`, `/v1/cache*` | `admin` |

Prefixes match whole path segments and are case-sensitive: `op://HomeLab/Tesco/` doesn't
cover `op://HomeLab/TescoOld/x`. Refusals return `403` with the refused refs or stack (never
values) and are written to the audit log as `materialize-denied`, `provision-denied` or
`rotate-denied`. Unknown tokens return `401`. With neither `HERALD_API_TOKEN` nor any keys set,
the API stays open, as before.

#### Creating a key: `herald new-key`

Run it inside the Herald container, which already has 1Password write access:

```sh
docker exec herald /herald new-key grocassist --vault HomeLab --item grocassist-herald-key \
  --allow op://HomeLab/Tesco/token [--can materialize] [--stacks grocassist] [--keys-file /data/keys.yaml]
```

It generates the token in memory, saves it to 1Password as `op://HomeLab/grocassist-herald-key/password`
(a new item; it refuses an item that already exists), appends the hash entry to the keys file
(`--keys-file`, else `HERALD_KEYS_FILE`, else `/data/keys.yaml`; created if missing, comments
kept) and prints that entry. The token is never printed or logged. Everything is validated
before 1Password is written. Restart Herald to load the key (and set `HERALD_KEYS_FILE` the
first time). The app then reads its key from 1Password. `scripts/new-api-key.sh` does the same
from a machine with the `op` CLI, printing the entry instead of writing it.

---

## `GET /v1/stats`

In-memory counters since Herald started. Public endpoint, no authentication.

```json
{
  "uptime_seconds": 3600,
  "total_syncs": 42,
  "total_resolved": 180,
  "total_cache_hits": 310,
  "total_stale_hits": 2,
  "total_failed": 0,
  "cache_hit_rate": 0.63
}
```

- `cache_hit_rate`: fraction of all fetches (resolved + cache_hits + stale_hits) served from cache
- Counters reset on Herald restart

---

## `GET /ping`

Liveness check. No authentication. Returns immediately with no external calls.

```json
{"ok": true}
```

---

## `GET /v1/health`

Provider health check. No authentication required. Result is **cached for 60 seconds**.

```json
{
  "status": "ok",
  "provisioner": "connect",
  "providers": [
    {
      "name": "1password-connect",
      "type": "connect_server",
      "status": "ok",
      "latency_ms": 10
    },
    {
      "name": "1password",
      "type": "service_account",
      "status": "ok"
    }
  ],
  "uptime_seconds": 3600
}
```

- `status`: `"ok"` or `"degraded"` (HTTP 503 when degraded)
- `provisioner`: `"connect"` or `"sdk"` — which backend handles `/v1/provision`
- `providers[].type`: `"connect_server"` or `"service_account"`
- `providers[].rate_limited_since`: RFC3339 timestamp if rate-limited

---

## `POST /v1/materialize/env`

Resolve `op://` references in env file content.

**Request:**
```json
{
  "stack": "myapp",
  "env_content": "APP_URL=https://example.com\nDB_PASSWORD=op://HomeLab/myapp/db_password\n",
  "out_path": "",
  "bypass_cache": false
}
```

- `stack`: Stack name (used for logging and the in-memory index)
- `env_content`: Raw env file content with `op://` refs
- `out_path`: If non-empty, also write resolved content to this path inside the Herald container
- `bypass_cache`: Force fresh fetch from 1Password (default: `false`)

**Response:**
```json
{
  "resolved": 1,
  "cache_hits": 0,
  "stale_hits": 0,
  "failed": 0,
  "duration_ms": 120,
  "content": "APP_URL=https://example.com\nDB_PASSWORD=xK9mP2qR7vNsLd\n"
}
```

- `content`: Complete resolved env file — all lines preserved, `op://` refs substituted
- `stale_hits`: Secrets served from an expired cache entry because the provider was rate-limited

---

## `POST /v1/provision`

Create or upsert a 1Password item. Requires `OP_PROVISION_TOKEN` configured in Herald.

Fields with empty values are auto-generated. If the item already exists, only **missing** fields are added — existing field values are never overwritten.

**Request:**
```json
{
  "vault": "HomeLab",
  "item": "myapp",
  "category": "login",
  "fields": {
    "db_password": {"concealed": true},
    "api_key": {"value": "known-value", "concealed": true},
    "username": {"value": "myapp-user"}
  }
}
```

**Response:**
```json
{
  "vault_id": "abc123...",
  "item_id": "xyz456...",
  "refs": {
    "db_password": "op://HomeLab/myapp/db_password",
    "api_key": "op://HomeLab/myapp/api_key",
    "username": "op://HomeLab/myapp/username"
  }
}
```

---

## `GET /v1/inventory`

Returns metadata about all stacks that have been synced. Persisted to disk via bbolt — survives Herald restarts.

```json
{
  "stacks": {
    "myapp": {
      "secrets": 3,
      "last_synced": "2026-02-28T22:00:00Z",
      "providers_used": ["1password-connect"],
      "policies": ["memory"]
    }
  }
}
```

---

## `GET /v1/inventory/{stack}`

Returns metadata for a single stack. Returns `404` if the stack has not been synced.

```json
{
  "secrets": 3,
  "last_synced": "2026-02-28T22:00:00Z",
  "providers_used": ["1password-connect"],
  "policies": ["memory"]
}
```

---

## `GET /v1/audit`

Query the audit log for secret access history. Returns an empty list if auditing is not enabled.

**Query params:** `stack`, `secret`, `hours`

```json
{
  "entries": [
    {
      "ts": "2026-02-28T22:00:00Z",
      "action": "materialize",
      "stack": "myapp",
      "provider": "1password-connect",
      "cache_hit": false,
      "duration_ms": 45
    },
    {
      "ts": "2026-02-28T23:00:00Z",
      "action": "rotate",
      "stack": "myapp",
      "secret": "myapp",
      "triggered_by": "rotation-webhook",
      "duration_ms": 0
    }
  ],
  "count": 2
}
```

Actions:
- `materialize` — a stack synced its secrets via `/v1/materialize/env`
- `rotate` — cache was invalidated and Komodo redeployment was triggered

---

## `POST /v1/rotate/{itemID}`

Invalidate cache for a 1Password item and redeploy all stacks referencing it.

`itemID` is the item title from the `op://` URI (e.g. `myapp` from `op://HomeLab/myapp/field`). Affects all vaults.

Redeployment uses a detached context with a 5-minute timeout — it continues even if the HTTP caller disconnects.

```json
{
  "item_id": "myapp",
  "cache_invalidated": 3,
  "stacks_redeployed": ["myapp-prod", "myapp-staging"]
}
```

---

## `POST /v1/rotate/{vault}/{itemID}`

Vault-scoped rotation. Invalidates cache entries and redeploys stacks only for the specific `vault/item` combination. Use when multiple vaults contain items with the same name.

```json
{
  "item_id": "myapp",
  "cache_invalidated": 2,
  "stacks_redeployed": ["myapp-prod"]
}
```

---

## `DELETE /v1/cache/{stack}`

Purge all cache entries for a stack and remove it from the inventory index. Returns the count of cache entries purged.

```json
{"status": "ok", "stack": "myapp", "entries_deleted": 3}
```

---

## `DELETE /v1/cache`

Flush the entire cache (all stacks, all entries). Does not affect the inventory index.
