# pastebin

A small pastebin. Paste text, get a short link, open it again. No accounts.

Live site: [https://paste.nirbhay.me](https://paste.nirbhay.me)

## Use it

Open the site, paste text, and choose **Create link**. Leave the id blank and one is generated. Type your own and the page checks that it is free before you submit.

**Open by id** on the homepage loads an existing paste. On the paste page, **Copy link** copies the URL and **Copy text** copies the paste.

## API

Store a paste:

```bash
curl -s -X POST https://paste.nirbhay.me/store \
  -H "Content-Type: application/json" \
  -d '{"text":"hello"}'
```

```json
{"id":"kOvjwW_"}
```

Optional `id` uses that id instead. A taken id returns `409` and `{"error":"id already taken"}`. An empty paste returns `400`. A paste over 1 MB returns `413`.

Read it back. Browsers get the HTML page. `curl` gets JSON:

```bash
curl -s https://paste.nirbhay.me/kOvjwW_ -H "Accept: application/json"
```

```json
{"text":"hello"}
```

Raw text is `GET /raw/:id`. A missing id is `404`. `GET /check/:id` returns `{"available":true}` or `{"available":false,"reason":"taken"}`. `GET /health` returns `{"status":"ok"}`.

`POST /store` is limited to 30 requests a minute per IP. `GET /check/:id` is limited to 60 requests a minute per IP.

## CLI

`cpaste` stores and reads pastes from a terminal. It talks to the live site by default; point it elsewhere with `--server URL` or the `CPASTE_SERVER` environment variable (default `https://paste.nirbhay.me`).

```bash
cpaste set hello world      # prints the paste URL
cpaste set --id my-notes -f notes.txt
cpaste get xK3pQ2ab         # prints the raw paste
cpaste check my-notes       # available, taken, or invalid id
```

Install with pip:

```bash
pip install 'git+https://github.com/err0rgod/pastebin.git#subdirectory=cli/python'
# or from a clone
pip install ./cli/python
```

Install with npm:

```bash
git clone https://github.com/err0rgod/pastebin.git
npm install -g ./pastebin/cli/npm
```

Install with Go:

```bash
go install github.com/err0rgod/pastebin/cmd/cpaste@latest
```

Or download the latest release binary with the install scripts:

```bash
# Linux and macOS
curl -fsSL https://raw.githubusercontent.com/err0rgod/pastebin/main/cli/install/install.sh | sh
```

```powershell
# Windows
irm https://raw.githubusercontent.com/err0rgod/pastebin/main/cli/install/install.ps1 | iex
```

## Run locally

Go and a C compiler are required. The SQLite driver uses cgo.

```powershell
go run ./cmd
```

Open http://localhost:8001.

| Variable | Default | Purpose |
|---|---|---|
| `PASTEBIN_DB` | `storage.db` in the directory you start from | SQLite file. Set an absolute path if you start the process from more than one directory. |
| `PASTEBIN_ADDR` | `:8001` | Listen address. |
| `PASTEBIN_TRUSTED_PROXY` | empty | IP of the reverse proxy. `X-Forwarded-Proto` and `X-Forwarded-For` are used only when the connection comes from this address. |

The process listens for HTTP. Put nginx or Caddy in front for HTTPS.

Ctrl+C, SIGINT, or SIGTERM stops new connections, finishes in-flight requests for up to 10 seconds, then closes the database.

## Layout

| Path | What it is |
|---|---|
| `cmd/` | Process entry |
| `cmd/cpaste/` | The cpaste command line client |
| `cli/` | Python and npm cpaste packages, plus the bare-metal install scripts |
| `internal/server/` | HTTP routes, pages, and limits |
| `storage/` | SQLite: save, get, missing, taken, busy |
| `web/` | HTML, CSS, logo, and the small page script |
| `deploy/` | systemd unit, nginx site, and the install script copied to the server |

## Deploy

[paste.nirbhay.me](https://paste.nirbhay.me) runs on the same machine as FlexURL. nginx terminates TLS and proxies to `127.0.0.1:8001`. The database file is `/var/lib/pastebin/storage.db`.

A push to `main` runs the tests, builds the binary, and restarts the service. The SSH key is the `DEPLOY_SSH_KEY` repository secret. It is not in this repo.
