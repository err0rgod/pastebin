"""Tests for the cpaste CLI against a real local HTTP server.

The fixture runs http.server.ThreadingHTTPServer in a background thread
implementing POST /store, GET /raw/<id> and GET /check/<id> per the API
contract, so the tests exercise the actual urllib client code.
"""

import io
import json
import re
import socket
import sys
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import pytest

from cpaste import __version__, cli

VALID_ID = re.compile(r"^[A-Za-z0-9_-]{1,64}$")


class TtyStdin(io.StringIO):
    """Stand-in for an interactive terminal stdin."""

    def isatty(self):
        return True


class PastebinHandler(BaseHTTPRequestHandler):
    """Minimal pastebin API backed by the server's state dict."""

    def log_message(self, *args):
        pass

    def _json(self, status, obj):
        body = json.dumps(obj).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_POST(self):
        state = self.server.state
        state["requests"] += 1
        if self.path != "/store":
            self._json(404, {"error": "not found"})
            return
        raw = self.rfile.read(int(self.headers.get("Content-Length", 0)))
        state["last_store_body"] = raw.decode()
        state["last_ua"] = self.headers.get("User-Agent", "")
        if state["store_status"]:
            self._json(state["store_status"], {"error": state["store_error"]})
            return
        if state["store_malformed"]:
            body = b"this is not json"
            self.send_response(200)
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
            return
        try:
            data = json.loads(raw)
        except ValueError:
            self._json(400, {"error": "bad json"})
            return
        paste_id = data.get("id") or "gen123"
        if paste_id in state["pastes"]:
            self._json(409, {"error": "id already taken"})
            return
        state["pastes"][paste_id] = data.get("text", "")
        self._json(200, {"id": paste_id})

    def do_GET(self):
        state = self.server.state
        state["requests"] += 1
        if self.path.startswith("/raw/"):
            paste_id = self.path[len("/raw/"):]
            if state["raw_status"]:
                self._json(state["raw_status"], {"error": "forced"})
                return
            if paste_id not in state["pastes"]:
                self.send_response(404)
                self.end_headers()
                return
            paste = state["pastes"][paste_id]
            body = paste if isinstance(paste, bytes) else paste.encode()
            self.send_response(200)
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
        elif self.path.startswith("/check/"):
            paste_id = self.path[len("/check/"):]
            if state["check_status"]:
                self._json(state["check_status"], {"error": "forced"})
                return
            if state["check_malformed"]:
                body = b"this is not json"
                self.send_response(200)
                self.send_header("Content-Length", str(len(body)))
                self.end_headers()
                self.wfile.write(body)
                return
            if not VALID_ID.match(paste_id):
                self._json(200, {"available": False, "reason": "invalid"})
            elif paste_id in state["pastes"]:
                self._json(200, {"available": False, "reason": "taken"})
            else:
                self._json(200, {"available": True})
        else:
            self.send_response(404)
            self.end_headers()


def start_server():
    """Start a test API server on a random port in a background thread."""
    server = ThreadingHTTPServer(("127.0.0.1", 0), PastebinHandler)
    server.state = {
        "pastes": {},
        "requests": 0,
        "last_store_body": "",
        "last_ua": "",
        "store_status": 0,
        "store_error": "",
        "store_malformed": False,
        "raw_status": 0,
        "check_status": 0,
        "check_malformed": False,
    }
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    server.url = f"http://127.0.0.1:{server.server_address[1]}"
    return server


def stop_server(server):
    server.shutdown()
    server.server_close()


@pytest.fixture()
def api():
    server = start_server()
    yield server
    stop_server(server)


class StallingHandler(BaseHTTPRequestHandler):
    """Sends the response headers and a partial body, then never finishes."""

    def log_message(self, *args):
        pass

    def handle_any(self):
        length = int(self.headers.get("Content-Length", 0))
        if length:
            self.rfile.read(length)
        self.send_response(200)
        self.send_header("Content-Length", "100")
        self.end_headers()
        try:
            self.wfile.write(b'{"id": "partial')
            self.wfile.flush()
        except OSError:
            return
        self.server.stopping.wait(30)

    do_GET = handle_any
    do_POST = handle_any


class BlackholeHandler(BaseHTTPRequestHandler):
    """Accepts the request and never sends a response."""

    def log_message(self, *args):
        pass

    def handle_any(self):
        length = int(self.headers.get("Content-Length", 0))
        if length:
            self.rfile.read(length)
        self.server.stopping.wait(30)

    do_GET = handle_any
    do_POST = handle_any


class TruncatingHandler(BaseHTTPRequestHandler):
    """Promises a full body, sends part of it, then closes politely."""

    def log_message(self, *args):
        pass

    def handle_any(self):
        length = int(self.headers.get("Content-Length", 0))
        if length:
            self.rfile.read(length)
        self.send_response(200)
        self.send_header("Content-Length", "100")
        self.end_headers()
        try:
            self.wfile.write(b'{"id": "short"')
            self.wfile.flush()
        except OSError:
            pass
        # Return without sending the remaining bytes; HTTP/1.0 closes the
        # connection, so the client sees a cleanly truncated body.

    do_GET = handle_any
    do_POST = handle_any


@pytest.fixture()
def hostile():
    """Start hostile servers; the returned callable takes a handler class.

    Handler threads are released when the test ends, so teardown never waits
    out a stalled response.
    """
    servers = []

    def _start(handler_cls):
        server = ThreadingHTTPServer(("127.0.0.1", 0), handler_cls)
        server.stopping = threading.Event()
        server.block_on_close = False  # stalled handler threads exit on their own
        thread = threading.Thread(target=server.serve_forever, daemon=True)
        thread.start()
        server.url = f"http://127.0.0.1:{server.server_address[1]}"
        servers.append(server)
        return server

    yield _start
    for server in servers:
        server.stopping.set()
        server.shutdown()
        server.server_close()


def run_cli(monkeypatch, capsys, url, argv, stdin_text=None):
    """Invoke the CLI with env and stdin patched, capturing output."""
    monkeypatch.setenv("CPASTE_SERVER", url)
    if stdin_text is None:
        monkeypatch.setattr(sys, "stdin", TtyStdin())
    else:
        monkeypatch.setattr(sys, "stdin", io.StringIO(stdin_text))
    code = cli.main(argv)
    out, err = capsys.readouterr()
    return code, out, err


def test_set_positional_text(api, monkeypatch, capsys):
    code, out, err = run_cli(monkeypatch, capsys, api.url, ["set", "hello", "world"])
    assert code == 0 and err == ""
    assert out == f"{api.url}/gen123\n"
    body = json.loads(api.state["last_store_body"])
    assert body == {"text": "hello world"}
    assert api.state["last_ua"] == f"cpaste/{__version__}"


def test_set_custom_id(api, monkeypatch, capsys):
    code, out, _ = run_cli(monkeypatch, capsys, api.url, ["set", "--id", "my-notes", "some text"])
    assert code == 0
    assert out == f"{api.url}/my-notes\n"
    body = json.loads(api.state["last_store_body"])
    assert body["id"] == "my-notes"
    assert body["text"] == "some text"


def test_set_conflict(api, monkeypatch, capsys):
    run_cli(monkeypatch, capsys, api.url, ["set", "--id", "taken", "one"])
    code, _, err = run_cli(monkeypatch, capsys, api.url, ["set", "--id", "taken", "two"])
    assert code == 1
    assert err == "cpaste: id already taken\n"


def test_set_empty_text(api, monkeypatch, capsys):
    code, _, err = run_cli(monkeypatch, capsys, api.url, ["set", "   "])
    assert code == 1
    assert err == "cpaste: nothing to paste\n"
    assert api.state["requests"] == 0


def test_set_no_source(api, monkeypatch, capsys):
    code, _, err = run_cli(monkeypatch, capsys, api.url, ["set"])
    assert code == 1
    assert err == "cpaste: nothing to paste\n"
    assert api.state["requests"] == 0


def test_set_from_file(api, monkeypatch, capsys, tmp_path):
    note = tmp_path / "note.txt"
    note.write_text("file contents\n", encoding="utf-8")
    code, _, err = run_cli(monkeypatch, capsys, api.url, ["set", "--file", str(note)])
    assert code == 0 and err == ""
    body = json.loads(api.state["last_store_body"])
    assert body["text"] == "file contents\n"


def test_set_oversize_file_rejected_locally(api, monkeypatch, capsys, tmp_path):
    big = tmp_path / "big.txt"
    big.write_bytes(b"a" * ((1 << 20) + 1))
    code, _, err = run_cli(monkeypatch, capsys, api.url, ["set", "--file", str(big)])
    assert code == 1
    assert err == "cpaste: paste is too large (max 1 MB)\n"
    assert api.state["requests"] == 0


def test_set_from_stdin(api, monkeypatch, capsys):
    code, _, err = run_cli(monkeypatch, capsys, api.url, ["set"], stdin_text="piped text")
    assert code == 0 and err == ""
    body = json.loads(api.state["last_store_body"])
    assert body["text"] == "piped text"


def test_set_positional_beats_file_and_stdin(api, monkeypatch, capsys, tmp_path):
    note = tmp_path / "note.txt"
    note.write_text("from file", encoding="utf-8")
    code, _, err = run_cli(
        monkeypatch,
        capsys,
        api.url,
        ["set", "from args", "--file", str(note)],
        stdin_text="from stdin",
    )
    assert code == 0 and err == ""
    body = json.loads(api.state["last_store_body"])
    assert body["text"] == "from args"


# Regression fixtures for non-UTF-8 input (see cli-contract.md): the bytes
# must not traceback; they are decoded with U+FFFD replacement and stored,
# byte-identical to what the Go and npm clients store for the same input.
INVALID_UTF8 = b"\xff\xfe\x00invalid"
INVALID_UTF8_REPLACED = "\ufffd\ufffd\x00invalid"


def test_set_file_with_invalid_utf8(api, monkeypatch, capsys, tmp_path):
    blob = tmp_path / "blob.bin"
    blob.write_bytes(INVALID_UTF8)
    code, _, err = run_cli(monkeypatch, capsys, api.url, ["set", "--file", str(blob)])
    assert code == 0 and err == ""
    body = json.loads(api.state["last_store_body"])
    assert body["text"] == INVALID_UTF8_REPLACED


def test_set_stdin_with_invalid_utf8(api, monkeypatch, capsys):
    class PipedBytes:
        """Stand-in for piped stdin carrying raw (non-UTF-8) bytes."""

        def __init__(self, data):
            self.buffer = io.BytesIO(data)

        def isatty(self):
            return False

    monkeypatch.setenv("CPASTE_SERVER", api.url)
    monkeypatch.setattr(sys, "stdin", PipedBytes(INVALID_UTF8))
    code = cli.main(["set"])
    _, err = capsys.readouterr()
    assert code == 0 and err == ""
    body = json.loads(api.state["last_store_body"])
    assert body["text"] == INVALID_UTF8_REPLACED


@pytest.mark.parametrize(
    "status,api_error,want",
    [
        (413, "paste exceeds 1 MB", "cpaste: paste is too large (max 1 MB)\n"),
        (429, "too many requests", "cpaste: rate limited, try again in a minute\n"),
        (400, "invalid id", "cpaste: invalid id\n"),
        (400, "", "cpaste: bad request\n"),
        (500, "boom", "cpaste: server returned 500\n"),
    ],
)
def test_set_error_statuses(api, monkeypatch, capsys, status, api_error, want):
    api.state["store_status"] = status
    api.state["store_error"] = api_error
    code, _, err = run_cli(monkeypatch, capsys, api.url, ["set", "hello"])
    assert code == 1
    assert err == want


def test_get(api, monkeypatch, capsys):
    api.state["pastes"]["abc"] = "exact body, no trailing newline"
    code, out, err = run_cli(monkeypatch, capsys, api.url, ["get", "abc"])
    assert code == 0 and err == ""
    assert out == "exact body, no trailing newline"


def test_get_not_found(api, monkeypatch, capsys):
    code, _, err = run_cli(monkeypatch, capsys, api.url, ["get", "missing"])
    assert code == 1
    assert err == "cpaste: paste not found\n"


def test_check_available(api, monkeypatch, capsys):
    code, out, _ = run_cli(monkeypatch, capsys, api.url, ["check", "fresh-id"])
    assert code == 0
    assert out == "available\n"


def test_check_taken(api, monkeypatch, capsys):
    api.state["pastes"]["used"] = "text"
    code, out, _ = run_cli(monkeypatch, capsys, api.url, ["check", "used"])
    assert code == 1
    assert out == "taken\n"


def test_check_invalid(api, monkeypatch, capsys):
    code, out, _ = run_cli(monkeypatch, capsys, api.url, ["check", "bad id"])
    assert code == 1
    assert out == "invalid id\n"


def test_get_binary_body(api, monkeypatch, capsys):
    """get writes the body bytes exactly, even when they are not UTF-8."""
    api.state["pastes"]["bin"] = b"\xff\xfe\x00 not utf-8"
    monkeypatch.setenv("CPASTE_SERVER", api.url)
    monkeypatch.setattr(sys, "stdin", TtyStdin())

    class RawStdout:
        def __init__(self):
            self.buffer = io.BytesIO()

    raw = RawStdout()
    monkeypatch.setattr(sys, "stdout", raw)
    code = cli.main(["get", "bin"])
    assert code == 0
    assert raw.buffer.getvalue() == b"\xff\xfe\x00 not utf-8"
    capsys.readouterr()  # drain stderr


def test_get_rate_limited(api, monkeypatch, capsys):
    api.state["raw_status"] = 429
    code, _, err = run_cli(monkeypatch, capsys, api.url, ["get", "abc"])
    assert code == 1
    assert err == "cpaste: rate limited, try again in a minute\n"


def test_check_rate_limited(api, monkeypatch, capsys):
    api.state["check_status"] = 429
    code, _, err = run_cli(monkeypatch, capsys, api.url, ["check", "abc"])
    assert code == 1
    assert err == "cpaste: rate limited, try again in a minute\n"


def test_set_malformed_json_on_200(api, monkeypatch, capsys):
    api.state["store_malformed"] = True
    code, _, err = run_cli(monkeypatch, capsys, api.url, ["set", "hi"])
    assert code == 1
    assert err == "cpaste: invalid response from server\n"


def test_check_malformed_json_on_200(api, monkeypatch, capsys):
    api.state["check_malformed"] = True
    code, _, err = run_cli(monkeypatch, capsys, api.url, ["check", "abc"])
    assert code == 1
    assert err == "cpaste: invalid response from server\n"


@pytest.mark.parametrize("argv", [["set", "hi"], ["get", "abc"], ["check", "abc"]])
def test_connection_refused(monkeypatch, capsys, argv):
    sock = socket.socket()
    sock.bind(("127.0.0.1", 0))
    port = sock.getsockname()[1]
    sock.close()
    url = f"http://127.0.0.1:{port}"
    code, _, err = run_cli(monkeypatch, capsys, url, argv)
    assert code == 1
    assert err == f"cpaste: could not reach {url}\n"


@pytest.mark.parametrize("argv", [["set", "hi"], ["get", "abc"], ["check", "abc"]])
def test_timeout_mid_body(hostile, monkeypatch, capsys, argv):
    """Regression: a stall while reading the response body must print the
    one-line timeout message, not crash with a traceback."""
    server = hostile(StallingHandler)
    monkeypatch.setattr(cli, "TIMEOUT", 0.3)
    code, _, err = run_cli(monkeypatch, capsys, server.url, argv)
    assert code == 1
    assert err == "cpaste: request timed out\n"


@pytest.mark.parametrize("argv", [["set", "hi"], ["get", "abc"], ["check", "abc"]])
def test_timeout_waiting_for_response(hostile, monkeypatch, capsys, argv):
    server = hostile(BlackholeHandler)
    monkeypatch.setattr(cli, "TIMEOUT", 0.3)
    code, _, err = run_cli(monkeypatch, capsys, server.url, argv)
    assert code == 1
    assert err == "cpaste: request timed out\n"


@pytest.mark.parametrize("argv", [["set", "hi"], ["get", "abc"], ["check", "abc"]])
def test_truncated_body(hostile, monkeypatch, capsys, argv):
    """Regression: a server that closes cleanly after delivering fewer bytes
    than Content-Length promised raises http.client.IncompleteRead (an
    HTTPException, not an OSError). It must surface as the one-line network
    error, not a traceback. Matches Go (unexpected EOF) and npm."""
    server = hostile(TruncatingHandler)
    code, _, err = run_cli(monkeypatch, capsys, server.url, argv)
    assert code == 1
    assert err == f"cpaste: could not reach {server.url}\n"


def test_server_precedence(monkeypatch, capsys):
    flag_server = start_server()
    env_server = start_server()
    try:
        monkeypatch.setenv("CPASTE_SERVER", env_server.url + "/")
        monkeypatch.setattr(sys, "stdin", TtyStdin())
        code = cli.main(["set", "--server", flag_server.url, "hi"])
        assert code == 0
        assert flag_server.state["requests"] == 1
        assert env_server.state["requests"] == 0
        capsys.readouterr()
        # Env-only resolution strips the trailing slash.
        code = cli.main(["set", "hi"])
        out, _ = capsys.readouterr()
        assert code == 0
        assert out == f"{env_server.url}/gen123\n"
    finally:
        stop_server(flag_server)
        stop_server(env_server)


def test_version(capsys):
    code = cli.main(["--version"])
    out, _ = capsys.readouterr()
    assert code == 0
    assert out == f"cpaste {__version__}\n"


def test_help(capsys):
    for flag in ("--help", "-h"):
        code = cli.main([flag])
        out, _ = capsys.readouterr()
        assert code == 0
        assert "cpaste set" in out


# --help after a subcommand is an unknown flag (matches Go and npm); it must
# not print subcommand help or exit 0.
@pytest.mark.parametrize(
    "argv",
    [[], ["nope"], ["set", "--bogus"], ["get"], ["set", "--help"], ["get", "--help"]],
)
def test_usage_errors(argv, capsys):
    code = cli.main(argv)
    out, err = capsys.readouterr()
    assert code == 1
    assert out == ""
    assert "usage:" in err.lower()
