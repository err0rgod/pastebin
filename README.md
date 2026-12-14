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

## Keeping it running

The process stops on Ctrl+C, SIGINT, or SIGTERM. It stops accepting new connections, finishes requests already in progress (up to 10 seconds), then closes the database. It does not restart itself. Build a binary with `go build -o pastebin.exe ./cmd`. On Windows, create a Task Scheduler task that runs `pastebin.exe` and set "If the task fails, restart every 1 minute". On Linux, use a systemd service with `Restart=on-failure`.

`GET /health` returns `{"status":"ok"}` when the database answers, and 503 with `{"status":"unavailable"}` when it does not.

## Where the code lives

`storage/sqlite.go` owns the file: open, save, get, and the errors for missing, taken, and busy. `internal/server` owns HTTP. Gin runs each request on its own goroutine, so there is no hand-written thread per user. Comments on `New`, `Setup`, `secureHeaders`, `limitWrites`, and `pasteURL` say why those pieces exist.

## Production

`paste.nirbhay.me` runs on the same machine as FlexURL. nginx terminates TLS and proxies to `127.0.0.1:8001`. The database file is `/var/lib/pastebin/storage.db`. A push to `main` builds the binary in GitHub Actions and restarts the `pastebin` service. The deploy key is the `DEPLOY_SSH_KEY` repository secret, not a file in this repo.
