# pastebin

A small pastebin. One process, one SQLite file, no accounts.

## Run

```powershell
go run ./cmd
```

Open http://localhost:8001.

## Environment

| Variable | Default | Purpose |
|---|---|---|
| `PASTEBIN_DB` | `storage.db` in the directory you start from | SQLite file. Set this to an absolute path so starting the process from another directory uses the same file. |
| `PASTEBIN_ADDR` | `:8001` | Listen address. |
| `PASTEBIN_TRUSTED_PROXY` | empty | IP of the reverse proxy. `X-Forwarded-Proto` and `X-Forwarded-For` are ignored unless the connection comes from this address. |

The server speaks HTTP. Put Caddy or nginx in front of it for HTTPS, and set `PASTEBIN_TRUSTED_PROXY` to that proxy's IP so paste links use `https`.
