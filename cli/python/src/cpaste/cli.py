"""Command line client for the pastebin service.

Stores, fetches and probes pastes over the JSON API. The server URL comes
from --server, then the CPASTE_SERVER environment variable, then the
default https://paste.nirbhay.me.
"""

import argparse
import http.client
import json
import os
import socket
import sys
import urllib.error
import urllib.parse
import urllib.request

from cpaste import __version__

DEFAULT_SERVER = "https://paste.nirbhay.me"
TIMEOUT = 15


class _Parser(argparse.ArgumentParser):
    """ArgumentParser following the cpaste usage contract: usage text to
    stderr and exit code 1 instead of argparse's default exit code 2."""

    def error(self, message):
        self.print_usage(sys.stderr)
        self.exit(1, f"cpaste: {message}\n")


def _build_parser():
    parser = _Parser(
        prog="cpaste",
        description="command line client for paste.nirbhay.me",
        epilog="examples:\n"
        "  cpaste set hello world\n"
        "  cpaste get xK3pQ2ab\n"
        "  cpaste check my-notes",
        formatter_class=argparse.RawDescriptionHelpFormatter,
    )
    parser.add_argument("--version", action="version", version=f"cpaste {__version__}")
    common = argparse.ArgumentParser(add_help=False)
    common.add_argument(
        "--server",
        help="server base URL (env CPASTE_SERVER, default https://paste.nirbhay.me)",
    )
    sub = parser.add_subparsers(dest="command", metavar="{set,get,check}")

    # add_help=False: --help is only valid as the first argument (cpaste
    # --help). After a subcommand it is an unknown flag, matching the Go and
    # npm implementations (usage to stderr, exit 1).
    p_set = sub.add_parser("set", parents=[common], add_help=False, help="store a paste")
    p_set.add_argument("text", nargs="*", help="text to paste (joined with a space)")
    p_set.add_argument("--id", help="store the paste under this id")
    p_set.add_argument("--file", "-f", help="read the paste text from a file")

    p_get = sub.add_parser("get", parents=[common], add_help=False, help="fetch a paste")
    p_get.add_argument("id", help="paste id")

    p_check = sub.add_parser("check", parents=[common], add_help=False, help="check whether an id is free")
    p_check.add_argument("id", help="paste id")
    return parser


def _fail(message):
    """Print a one-line error and return exit code 1."""
    print(f"cpaste: {message}", file=sys.stderr)
    return 1


def _resolve_server(flag_value):
    """Apply the --server > CPASTE_SERVER > default precedence."""
    server = flag_value or os.environ.get("CPASTE_SERVER") or DEFAULT_SERVER
    return server.rstrip("/")


def _net_error(server, err):
    """Describe a failed request in one short phrase."""
    reason = getattr(err, "reason", err)
    if isinstance(reason, (TimeoutError, socket.timeout)) or "timed out" in str(reason).lower():
        return "request timed out"
    return f"could not reach {server}"


def _request(url, data=None):
    """Send one request and return (status, body bytes).

    Every request carries the cpaste user agent and a 15 second timeout.
    urllib.error.URLError propagates to the caller for network failures,
    including failures that strike while the response body is being read.
    """
    req = urllib.request.Request(url, data=data)
    req.add_header("User-Agent", f"cpaste/{__version__}")
    if data is not None:
        req.add_header("Content-Type", "application/json")
    try:
        try:
            with urllib.request.urlopen(req, timeout=TIMEOUT) as resp:
                return resp.status, resp.read()
        except urllib.error.HTTPError as e:
            return e.code, e.read()
    except urllib.error.URLError:
        raise
    except (OSError, http.client.HTTPException) as e:
        # Failures raised by resp.read() are not URLErrors: a timeout or
        # reset is a bare OSError (e.g. TimeoutError), and a server that
        # closes politely after fewer bytes than Content-Length promised
        # raises http.client.IncompleteRead, an HTTPException. Wrap both so
        # callers route every network failure through the same one-line
        # error path.
        raise urllib.error.URLError(e) from e


def _paste_text(args):
    """Pick the text source: positional args, then --file, then piped stdin.

    Returns (text, error); exactly one of the two is None. Bytes that are
    not valid UTF-8 are replaced with U+FFFD, matching the Go and npm
    clients (see cli-contract.md); the request then carries valid UTF-8,
    which the server accepts.
    """
    if args.text:
        return " ".join(args.text), None
    if args.file:
        try:
            if os.path.isfile(args.file) and os.path.getsize(args.file) > 1 << 20:
                return None, "paste is too large (max 1 MB)"
            with open(args.file, encoding="utf-8", errors="replace") as fh:
                return fh.read(), None
        except OSError as e:
            return None, f"cannot read {args.file}: {e.strerror or e}"
    if not sys.stdin.isatty():
        try:
            # Read raw bytes and decode with replacement so non-UTF-8 piped
            # input mangles instead of raising UnicodeDecodeError. Test
            # doubles and other text streams have no .buffer; their read()
            # already returns str.
            stream = getattr(sys.stdin, "buffer", None)
            if stream is not None:
                return stream.read().decode("utf-8", errors="replace"), None
            return sys.stdin.read(), None
        except OSError as e:
            return None, f"cannot read stdin: {e}"
    return None, "nothing to paste"


def _cmd_set(args):
    text, error = _paste_text(args)
    if error is not None:
        return _fail(error)
    if text.strip() == "":
        return _fail("nothing to paste")
    server = _resolve_server(args.server)
    body = {"text": text}
    if args.id:
        body["id"] = args.id
    try:
        status, payload = _request(server + "/store", json.dumps(body).encode("utf-8"))
    except urllib.error.URLError as e:
        return _fail(_net_error(server, e))
    if status == 200:
        try:
            paste_id = json.loads(payload.decode("utf-8")).get("id", "")
        except (ValueError, UnicodeDecodeError, AttributeError):
            paste_id = ""
        if not paste_id:
            return _fail("invalid response from server")
        sys.stdout.write(f"{server}/{paste_id}\n")
        return 0
    if status == 409:
        return _fail("id already taken")
    if status == 413:
        return _fail("paste is too large (max 1 MB)")
    if status == 429:
        return _fail("rate limited, try again in a minute")
    if status == 400:
        message = "bad request"
        try:
            detail = json.loads(payload.decode("utf-8")).get("error", "")
            if detail:
                message = detail
        except (ValueError, UnicodeDecodeError, AttributeError):
            pass
        return _fail(message)
    return _fail(f"server returned {status}")


def _cmd_get(args):
    server = _resolve_server(args.server)
    url = server + "/raw/" + urllib.parse.quote(args.id, safe="")
    try:
        status, payload = _request(url)
    except urllib.error.URLError as e:
        return _fail(_net_error(server, e))
    if status == 200:
        # Write the raw bytes, exactly as received (see cli-contract.md);
        # decoding and re-encoding could alter non-UTF-8 content.
        sys.stdout.buffer.write(payload)
        return 0
    if status == 404:
        return _fail("paste not found")
    if status == 429:
        return _fail("rate limited, try again in a minute")
    return _fail(f"server returned {status}")


def _cmd_check(args):
    server = _resolve_server(args.server)
    url = server + "/check/" + urllib.parse.quote(args.id, safe="")
    try:
        status, payload = _request(url)
    except urllib.error.URLError as e:
        return _fail(_net_error(server, e))
    if status == 429:
        return _fail("rate limited, try again in a minute")
    if status != 200:
        return _fail(f"server returned {status}")
    try:
        result = json.loads(payload.decode("utf-8"))
    except (ValueError, UnicodeDecodeError):
        return _fail("invalid response from server")
    if result.get("available"):
        print("available")
        return 0
    reason = result.get("reason", "")
    if reason == "invalid":
        print("invalid id")
    elif reason in ("taken", ""):
        print("taken")
    else:
        print(reason)
    return 1


def main(argv=None):
    """Run one cpaste invocation and return the exit code.

    The console script wraps this with sys.exit(main()).
    """
    parser = _build_parser()
    try:
        args = parser.parse_args(argv)
    except SystemExit as e:  # --help, --version and usage errors
        return e.code if isinstance(e.code, int) else 1
    if args.command == "set":
        return _cmd_set(args)
    if args.command == "get":
        return _cmd_get(args)
    if args.command == "check":
        return _cmd_check(args)
    parser.print_help(sys.stderr)
    return 1


if __name__ == "__main__":
    sys.exit(main())
