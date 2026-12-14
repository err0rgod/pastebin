# Production checklist

What is already in place: concurrent HTTP requests, SQLite storage, a 1 MB body limit, id validation, a 409 when an id is taken, escaped HTML, and `nosniff` plus `Referrer-Policy`.

## Database under more than one writer

- [x] Turn on WAL (`PRAGMA journal_mode=WAL`) so reads are not blocked by one save.
- [x] Set a busy timeout (about 5 seconds) so a second save waits instead of failing with "database is locked".
- [x] Map that locked error to a 503 with a clear message, not "could not save".
- [x] Call `db.Ping()` in `New()` so a bad path fails at startup.
- [x] Close the database on shutdown.

## Failures that currently look like "not found"

- [x] In `Get`, return not-found only for `sql.ErrNoRows`. Any other database error should be a 500.
- [x] Do the same for the HTML page, the raw route, and `/check/:id`.

## Configuration

- [x] Read the database path and listen address from the environment, with the current values as defaults.
- [x] Stop using a relative `storage.db` path. A restart from another directory must not create a second database.
- [x] Document the required environment variables.

## Security of a public server

- [x] Store paste text unchanged and escape it on the page. Reject text that is not valid UTF-8. Ids must match the existing pattern.
- [x] Put the process behind HTTPS. Trust `X-Forwarded-Proto` only from a known proxy.
- [x] Add a per-IP rate limit on `POST /store` and `GET /check/:id` so one client cannot fill the disk or hammer the id check.
- [x] Add a request timeout so a slow client cannot hold a connection open.
- [x] Keep the 1 MB cap. Reject oversize bodies with 413 before inserting.
- [x] Add a `Content-Security-Policy` that only allows this site's own CSS and script.

## Running it

- [x] Shut down on SIGINT and SIGTERM: stop accepting requests, finish the ones in flight, then close the database.
- [x] Add `GET /health` that pings the database and returns 503 when it cannot.
- [x] Log the listen address, database path, and fatal errors. Do not log paste bodies.
- [x] Run it under a process manager so it restarts after a crash.

## Proof

- [x] Test save, get, missing id, duplicate id, empty body, oversize body, and invalid id.
- [x] Test two saves at the same time and confirm one waits or returns 503, and no paste is lost.
- [x] Run those tests in CI on every push.

## Explicitly later

- [ ] Paste expiry. The current product keeps a paste until someone removes the database.
- [ ] Delete, accounts, and syntax highlighting. Not required for a public single-server launch.
