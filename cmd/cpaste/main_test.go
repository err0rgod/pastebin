package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// testAPI is a minimal in-memory pastebin API for exercising the CLI
// over real HTTP. storeStatus/storeError force an error response from /store;
// storeMalformed/checkMalformed force a 200 with a non-JSON body; rawStatus
// and checkStatus force an error response from /raw/<id> and /check/<id>.
type testAPI struct {
	mu             sync.Mutex
	pastes         map[string]string
	lastStoreBody  string
	lastUA         string
	requests       int
	storeStatus    int
	storeError     string
	storeMalformed bool
	rawStatus      int
	checkStatus    int
	checkMalformed bool
}

func newTestServer(t *testing.T) (*httptest.Server, *testAPI) {
	t.Helper()
	api := &testAPI{pastes: map[string]string{}}
	server := httptest.NewServer(api)
	t.Cleanup(server.Close)
	return server, api
}

func (a *testAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.requests++
	switch {
	case r.URL.Path == "/store" && r.Method == http.MethodPost:
		body, _ := io.ReadAll(r.Body)
		a.lastStoreBody = string(body)
		a.lastUA = r.Header.Get("User-Agent")
		if a.storeStatus != 0 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(a.storeStatus)
			fmt.Fprintf(w, `{"error":%q}`, a.storeError)
			return
		}
		if a.storeMalformed {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, "this is not json")
			return
		}
		var in struct {
			ID   string `json:"id"`
			Text string `json:"text"`
		}
		if err := json.Unmarshal(body, &in); err != nil {
			http.Error(w, `{"error":"bad json"}`, http.StatusBadRequest)
			return
		}
		id := in.ID
		if id == "" {
			id = "gen123"
		}
		if _, exists := a.pastes[id]; exists {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			fmt.Fprint(w, `{"error":"id already taken"}`)
			return
		}
		a.pastes[id] = in.Text
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"id":%q}`, id)
	case strings.HasPrefix(r.URL.Path, "/raw/"):
		if a.rawStatus != 0 {
			w.WriteHeader(a.rawStatus)
			return
		}
		id := strings.TrimPrefix(r.URL.Path, "/raw/")
		text, ok := a.pastes[id]
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		io.WriteString(w, text)
	case strings.HasPrefix(r.URL.Path, "/check/"):
		if a.checkStatus != 0 {
			w.WriteHeader(a.checkStatus)
			return
		}
		if a.checkMalformed {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, "this is not json")
			return
		}
		id := strings.TrimPrefix(r.URL.Path, "/check/")
		w.Header().Set("Content-Type", "application/json")
		if !validTestID(id) {
			fmt.Fprint(w, `{"available":false,"reason":"invalid"}`)
			return
		}
		if _, ok := a.pastes[id]; ok {
			fmt.Fprint(w, `{"available":false,"reason":"taken"}`)
			return
		}
		fmt.Fprint(w, `{"available":true}`)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func validTestID(id string) bool {
	if id == "" || len(id) > 64 {
		return false
	}
	for _, c := range id {
		ok := c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-'
		if !ok {
			return false
		}
	}
	return true
}

// runCLI invokes run against the test server with no piped stdin.
func runCLI(t *testing.T, server string, args ...string) (int, string, string) {
	t.Helper()
	t.Setenv("CPASTE_SERVER", server)
	var stdout, stderr bytes.Buffer
	code := run(args, nil, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

func TestSetPositionalText(t *testing.T) {
	server, api := newTestServer(t)
	code, stdout, stderr := runCLI(t, server.URL, "set", "hello", "world")
	if code != 0 || stderr != "" {
		t.Fatalf("code %d stderr %q", code, stderr)
	}
	if stdout != server.URL+"/gen123\n" {
		t.Fatalf("stdout %q", stdout)
	}
	var body map[string]string
	if err := json.Unmarshal([]byte(api.lastStoreBody), &body); err != nil {
		t.Fatal(err)
	}
	if body["text"] != "hello world" {
		t.Fatalf("stored text %q", body["text"])
	}
	if _, hasID := body["id"]; hasID {
		t.Fatalf("unexpected id in body %s", api.lastStoreBody)
	}
	if api.lastUA != "cpaste/"+version {
		t.Fatalf("user agent %q", api.lastUA)
	}
}

func TestSetCustomID(t *testing.T) {
	server, api := newTestServer(t)
	code, stdout, _ := runCLI(t, server.URL, "set", "--id", "my-notes", "some text")
	if code != 0 {
		t.Fatalf("code %d", code)
	}
	if stdout != server.URL+"/my-notes\n" {
		t.Fatalf("stdout %q", stdout)
	}
	var body map[string]string
	json.Unmarshal([]byte(api.lastStoreBody), &body)
	if body["id"] != "my-notes" || body["text"] != "some text" {
		t.Fatalf("body %s", api.lastStoreBody)
	}
}

func TestSetConflict(t *testing.T) {
	server, _ := newTestServer(t)
	runCLI(t, server.URL, "set", "--id", "taken", "one")
	code, _, stderr := runCLI(t, server.URL, "set", "--id", "taken", "two")
	if code != 1 || stderr != "cpaste: id already taken\n" {
		t.Fatalf("code %d stderr %q", code, stderr)
	}
}

func TestSetEmptyText(t *testing.T) {
	server, api := newTestServer(t)
	code, _, stderr := runCLI(t, server.URL, "set", "   ")
	if code != 1 || stderr != "cpaste: nothing to paste\n" {
		t.Fatalf("code %d stderr %q", code, stderr)
	}
	if api.requests != 0 {
		t.Fatalf("expected no HTTP call, got %d", api.requests)
	}
}

func TestSetNoSource(t *testing.T) {
	server, _ := newTestServer(t)
	code, _, stderr := runCLI(t, server.URL, "set")
	if code != 1 || stderr != "cpaste: nothing to paste\n" {
		t.Fatalf("code %d stderr %q", code, stderr)
	}
}

func TestSetFromFile(t *testing.T) {
	server, api := newTestServer(t)
	path := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(path, []byte("file contents\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, stderr := runCLI(t, server.URL, "set", "--file", path)
	if code != 0 {
		t.Fatalf("code %d stderr %q", code, stderr)
	}
	var body map[string]string
	json.Unmarshal([]byte(api.lastStoreBody), &body)
	if body["text"] != "file contents\n" {
		t.Fatalf("stored text %q", body["text"])
	}
}

func TestSetOversizeFileRejectedLocally(t *testing.T) {
	server, api := newTestServer(t)
	path := filepath.Join(t.TempDir(), "big.txt")
	if err := os.WriteFile(path, bytes.Repeat([]byte("a"), int(maxPasteBytes)+1), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, stderr := runCLI(t, server.URL, "set", "--file", path)
	if code != 1 || stderr != "cpaste: paste is too large (max 1 MB)\n" {
		t.Fatalf("code %d stderr %q", code, stderr)
	}
	if api.requests != 0 {
		t.Fatalf("expected no HTTP call, got %d", api.requests)
	}
}

func TestSetFromStdin(t *testing.T) {
	server, api := newTestServer(t)
	t.Setenv("CPASTE_SERVER", server.URL)
	var stdout, stderr bytes.Buffer
	code := run([]string{"set"}, strings.NewReader("piped text"), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("code %d stderr %q", code, stderr.String())
	}
	var body map[string]string
	json.Unmarshal([]byte(api.lastStoreBody), &body)
	if body["text"] != "piped text" {
		t.Fatalf("stored text %q", body["text"])
	}
}

func TestSetPositionalBeatsFileAndStdin(t *testing.T) {
	server, api := newTestServer(t)
	t.Setenv("CPASTE_SERVER", server.URL)
	path := filepath.Join(t.TempDir(), "note.txt")
	os.WriteFile(path, []byte("from file"), 0o600)
	var stdout, stderr bytes.Buffer
	code := run([]string{"set", "from args", "--file", path}, strings.NewReader("from stdin"), &stdout, &stderr)
	if code != 0 {
		t.Fatalf("code %d stderr %q", code, stderr.String())
	}
	var body map[string]string
	json.Unmarshal([]byte(api.lastStoreBody), &body)
	if body["text"] != "from args" {
		t.Fatalf("stored text %q", body["text"])
	}
}

func TestSetErrorStatuses(t *testing.T) {
	server, api := newTestServer(t)
	cases := []struct {
		status int
		apiErr string
		want   string
	}{
		{http.StatusRequestEntityTooLarge, "paste exceeds 1 MB", "cpaste: paste is too large (max 1 MB)\n"},
		{http.StatusTooManyRequests, "too many requests", "cpaste: rate limited, try again in a minute\n"},
		{http.StatusBadRequest, "invalid id", "cpaste: invalid id\n"},
		{http.StatusBadRequest, "", "cpaste: bad request\n"},
		{http.StatusInternalServerError, "boom", "cpaste: server returned 500\n"},
	}
	for _, tc := range cases {
		api.storeStatus = tc.status
		api.storeError = tc.apiErr
		code, _, stderr := runCLI(t, server.URL, "set", "hello")
		if code != 1 || stderr != tc.want {
			t.Fatalf("status %d: code %d stderr %q want %q", tc.status, code, stderr, tc.want)
		}
	}
	api.storeStatus = 0
}

func TestGet(t *testing.T) {
	server, api := newTestServer(t)
	api.pastes["abc"] = "exact body, no trailing newline"
	code, stdout, stderr := runCLI(t, server.URL, "get", "abc")
	if code != 0 || stderr != "" {
		t.Fatalf("code %d stderr %q", code, stderr)
	}
	if stdout != "exact body, no trailing newline" {
		t.Fatalf("stdout %q", stdout)
	}
}

func TestGetNotFound(t *testing.T) {
	server, _ := newTestServer(t)
	code, _, stderr := runCLI(t, server.URL, "get", "missing")
	if code != 1 || stderr != "cpaste: paste not found\n" {
		t.Fatalf("code %d stderr %q", code, stderr)
	}
}

func TestCheckAvailable(t *testing.T) {
	server, _ := newTestServer(t)
	code, stdout, _ := runCLI(t, server.URL, "check", "fresh-id")
	if code != 0 || stdout != "available\n" {
		t.Fatalf("code %d stdout %q", code, stdout)
	}
}

func TestCheckTaken(t *testing.T) {
	server, api := newTestServer(t)
	api.pastes["used"] = "text"
	code, stdout, _ := runCLI(t, server.URL, "check", "used")
	if code != 1 || stdout != "taken\n" {
		t.Fatalf("code %d stdout %q", code, stdout)
	}
}

func TestCheckInvalid(t *testing.T) {
	server, _ := newTestServer(t)
	code, stdout, _ := runCLI(t, server.URL, "check", "bad id")
	if code != 1 || stdout != "invalid id\n" {
		t.Fatalf("code %d stdout %q", code, stdout)
	}
}

func TestGetAndCheckRateLimited(t *testing.T) {
	server, api := newTestServer(t)
	api.rawStatus = http.StatusTooManyRequests
	code, _, stderr := runCLI(t, server.URL, "get", "abc")
	if code != 1 || stderr != "cpaste: rate limited, try again in a minute\n" {
		t.Fatalf("get: code %d stderr %q", code, stderr)
	}
	api.checkStatus = http.StatusTooManyRequests
	code, _, stderr = runCLI(t, server.URL, "check", "abc")
	if code != 1 || stderr != "cpaste: rate limited, try again in a minute\n" {
		t.Fatalf("check: code %d stderr %q", code, stderr)
	}
}

func TestSetMalformedJSONOn200(t *testing.T) {
	server, api := newTestServer(t)
	api.storeMalformed = true
	code, _, stderr := runCLI(t, server.URL, "set", "hi")
	if code != 1 || stderr != "cpaste: invalid response from server\n" {
		t.Fatalf("code %d stderr %q", code, stderr)
	}
}

func TestCheckMalformedJSONOn200(t *testing.T) {
	server, api := newTestServer(t)
	api.checkMalformed = true
	code, _, stderr := runCLI(t, server.URL, "check", "abc")
	if code != 1 || stderr != "cpaste: invalid response from server\n" {
		t.Fatalf("code %d stderr %q", code, stderr)
	}
}

func TestConnectionRefused(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := "http://" + listener.Addr().String()
	listener.Close()
	for _, args := range [][]string{{"set", "hi"}, {"get", "abc"}, {"check", "abc"}} {
		code, _, stderr := runCLI(t, server, args...)
		want := "cpaste: could not reach " + server + "\n"
		if code != 1 || stderr != want {
			t.Fatalf("args %v: code %d stderr %q want %q", args, code, stderr, want)
		}
	}
}

func TestRequestTimeout(t *testing.T) {
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release // hold the response open until the test ends
	}))
	t.Cleanup(func() {
		close(release) // unblock the handlers so Close does not wait
		server.Close()
	})
	oldClient := client
	client = &http.Client{Timeout: 300 * time.Millisecond}
	t.Cleanup(func() { client = oldClient })
	for _, args := range [][]string{{"set", "hi"}, {"get", "abc"}, {"check", "abc"}} {
		code, _, stderr := runCLI(t, server.URL, args...)
		if code != 1 || stderr != "cpaste: request timed out\n" {
			t.Fatalf("args %v: code %d stderr %q", args, code, stderr)
		}
	}
}

// TestConnectionDiesMidBody pins the wording for a server that accepts the
// request, promises a 100 byte body, delivers part of it, then kills the
// connection. All subcommands report "could not reach <server>", matching
// the Python and npm truncation fixtures; none leak raw stdlib error text
// like "unexpected EOF".
func TestConnectionDiesMidBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		conn, buf, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Errorf("hijack: %v", err)
			return
		}
		defer conn.Close()
		buf.WriteString("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 100\r\n\r\n")
		buf.WriteString(`{"id": "partial`)
		buf.Flush()
		// Closing with bytes still owed leaves the client's body read dead.
	}))
	t.Cleanup(server.Close)
	for _, args := range [][]string{{"set", "hi"}, {"get", "abc"}, {"check", "abc"}} {
		code, _, stderr := runCLI(t, server.URL, args...)
		want := "cpaste: could not reach " + server.URL + "\n"
		if code != 1 || stderr != want {
			t.Fatalf("args %v: code %d stderr %q want %q", args, code, stderr, want)
		}
	}
}

func TestServerPrecedence(t *testing.T) {
	flagServer, flagAPI := newTestServer(t)
	envServer, envAPI := newTestServer(t)
	t.Setenv("CPASTE_SERVER", envServer.URL+"/")
	var stdout, stderr bytes.Buffer
	code := run([]string{"set", "--server", flagServer.URL, "hi"}, nil, &stdout, &stderr)
	if code != 0 {
		t.Fatalf("code %d stderr %q", code, stderr.String())
	}
	if flagAPI.requests != 1 || envAPI.requests != 0 {
		t.Fatalf("flag server got %d, env server got %d", flagAPI.requests, envAPI.requests)
	}
	// Env-only resolution strips the trailing slash.
	code, stdoutStr, _ := runCLI(t, envServer.URL+"/", "set", "hi")
	if code != 0 || stdoutStr != envServer.URL+"/gen123\n" {
		t.Fatalf("code %d stdout %q", code, stdoutStr)
	}
}

func TestVersion(t *testing.T) {
	var stdout, stderr bytes.Buffer
	code := run([]string{"--version"}, nil, &stdout, &stderr)
	if code != 0 || stdout.String() != "cpaste "+version+"\n" {
		t.Fatalf("code %d stdout %q", code, stdout.String())
	}
}

func TestUsage(t *testing.T) {
	var stdout, stderr bytes.Buffer
	for _, flag := range []string{"--help", "-h"} {
		stdout.Reset()
		stderr.Reset()
		if code := run([]string{flag}, nil, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "cpaste set") {
			t.Fatalf("help %s: code %d stdout %q", flag, code, stdout.String())
		}
	}
	// --help after a subcommand is an unknown flag (matches Python and npm).
	for _, args := range [][]string{{"nope"}, {"set", "--bogus"}, {"set", "--help"}, {"get"}, {}} {
		stdout.Reset()
		stderr.Reset()
		code := run(args, nil, &stdout, &stderr)
		if code != 1 || !strings.Contains(stderr.String(), "Usage:") {
			t.Fatalf("args %v: code %d stderr %q", args, code, stderr.String())
		}
	}
}
