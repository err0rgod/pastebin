// Command cpaste is the command line client for the pastebin service.
// It stores, fetches and probes pastes over the JSON API. The server URL
// comes from --server, then the CPASTE_SERVER environment variable, then
// the default https://paste.nirbhay.me.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// version is injected at release time via -ldflags "-X main.version=x.y.z".
var version = "dev"

const defaultServer = "https://paste.nirbhay.me"

const usage = `cpaste - command line client for paste.nirbhay.me

Usage:
  cpaste set [text...] [--id ID] [--file PATH] [--server URL]
  cpaste get <id> [--server URL]
  cpaste check <id> [--server URL]
  cpaste --version

Options:
  --server URL  server base URL (env CPASTE_SERVER, default https://paste.nirbhay.me)
  --id ID       store the paste under this id (set only)
  --file, -f    read the paste text from a file (set only)

Examples:
  cpaste set hello world
  cpaste get xK3pQ2ab
  cpaste check my-notes
`

var client = &http.Client{Timeout: 15 * time.Second}

func main() {
	os.Exit(run(os.Args[1:], stdinPipe(), os.Stdout, os.Stderr))
}

// stdinPipe returns os.Stdin when stdin is piped, nil for a terminal.
func stdinPipe() io.Reader {
	stat, err := os.Stdin.Stat()
	if err != nil || stat.Mode()&os.ModeCharDevice != 0 {
		return nil
	}
	return os.Stdin
}

// run dispatches one cpaste invocation. stdin is non-nil only when the
// caller detected piped input.
func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 1
	}
	switch args[0] {
	case "set":
		return cmdSet(args[1:], stdin, stdout, stderr)
	case "get":
		return cmdGet(args[1:], stdout, stderr)
	case "check":
		return cmdCheck(args[1:], stdout, stderr)
	case "--version":
		fmt.Fprintf(stdout, "cpaste %s\n", version)
		return 0
	case "--help", "-h":
		fmt.Fprint(stdout, usage)
		return 0
	default:
		return usageFail(stderr, fmt.Errorf("unknown command %q", args[0]))
	}
}

// flags holds the parsed subcommand flags; positional holds the rest.
type flags struct {
	positional []string
	server     string
	id         string
	file       string
}

// parseFlags splits args into flags and positional arguments.
// Everything after "--" is positional.
func parseFlags(args []string) (flags, error) {
	var f flags
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			f.positional = append(f.positional, args[i+1:]...)
			break
		}
		if !strings.HasPrefix(a, "-") {
			f.positional = append(f.positional, a)
			continue
		}
		name, value, hasValue := a, "", false
		if j := strings.IndexByte(a, '='); j >= 0 {
			name, value, hasValue = a[:j], a[j+1:], true
		}
		var dest *string
		switch name {
		case "--server":
			dest = &f.server
		case "--id":
			dest = &f.id
		case "--file", "-f":
			dest = &f.file
		default:
			return f, fmt.Errorf("unknown flag %s", name)
		}
		if !hasValue {
			i++
			if i >= len(args) {
				return f, fmt.Errorf("flag %s needs a value", name)
			}
			value = args[i]
		}
		*dest = value
	}
	return f, nil
}

// resolveServer applies the --server > CPASTE_SERVER > default precedence.
func resolveServer(flagValue string) string {
	server := flagValue
	if server == "" {
		server = os.Getenv("CPASTE_SERVER")
	}
	if server == "" {
		server = defaultServer
	}
	return strings.TrimRight(server, "/")
}

// newRequest builds a request with the cpaste user agent.
func newRequest(method, target string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequest(method, target, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "cpaste/"+version)
	return req, nil
}

// fail prints a one-line error and returns exit code 1.
func fail(stderr io.Writer, err error) int {
	fmt.Fprintf(stderr, "cpaste: %v\n", err)
	return 1
}

// usageFail reports bad command line usage: the error, then usage text.
func usageFail(stderr io.Writer, err error) int {
	fmt.Fprintf(stderr, "cpaste: %v\n\n", err)
	fmt.Fprint(stderr, usage)
	return 1
}

// netError describes a failed request in one short phrase.
func netError(server string, err error) error {
	var nerr net.Error
	if errors.As(err, &nerr) && nerr.Timeout() {
		return errors.New("request timed out")
	}
	return fmt.Errorf("could not reach %s", server)
}

func cmdSet(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	f, err := parseFlags(args)
	if err != nil {
		return usageFail(stderr, err)
	}
	text, err := pasteText(f, stdin)
	if err != nil {
		return fail(stderr, err)
	}
	if strings.TrimSpace(text) == "" {
		return fail(stderr, errors.New("nothing to paste"))
	}
	server := resolveServer(f.server)
	payload, err := json.Marshal(struct {
		ID   string `json:"id,omitempty"`
		Text string `json:"text"`
	}{ID: f.id, Text: text})
	if err != nil {
		return fail(stderr, err)
	}
	req, err := newRequest(http.MethodPost, server+"/store", bytes.NewReader(payload))
	if err != nil {
		return fail(stderr, err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return fail(stderr, netError(server, err))
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		// Read the body fully before parsing so a connection dying
		// mid-body reports "could not reach", while a complete but
		// non-JSON body reports "invalid response from server".
		payload, err := io.ReadAll(resp.Body)
		if err != nil {
			return fail(stderr, netError(server, err))
		}
		var out struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(payload, &out); err != nil || out.ID == "" {
			return fail(stderr, errors.New("invalid response from server"))
		}
		fmt.Fprintf(stdout, "%s/%s\n", server, out.ID)
		return 0
	case http.StatusConflict:
		return fail(stderr, errors.New("id already taken"))
	case http.StatusRequestEntityTooLarge:
		return fail(stderr, errors.New("paste is too large (max 1 MB)"))
	case http.StatusTooManyRequests:
		return fail(stderr, errors.New("rate limited, try again in a minute"))
	case http.StatusBadRequest:
		var out struct {
			Error string `json:"error"`
		}
		msg := "bad request"
		if json.NewDecoder(resp.Body).Decode(&out) == nil && out.Error != "" {
			msg = out.Error
		}
		return fail(stderr, errors.New(msg))
	default:
		return fail(stderr, fmt.Errorf("server returned %d", resp.StatusCode))
	}
}

const maxPasteBytes int64 = 1 << 20

// pasteText picks the text source: positional args, then --file, then piped stdin.
func pasteText(f flags, stdin io.Reader) (string, error) {
	if len(f.positional) > 0 {
		return strings.Join(f.positional, " "), nil
	}
	if f.file != "" {
		info, err := os.Stat(f.file)
		if err != nil {
			return "", fmt.Errorf("cannot read %s: %w", f.file, err)
		}
		if info.Mode().IsRegular() && info.Size() > maxPasteBytes {
			return "", errors.New("paste is too large (max 1 MB)")
		}
		data, err := os.ReadFile(f.file)
		if err != nil {
			return "", fmt.Errorf("cannot read %s: %w", f.file, err)
		}
		return string(data), nil
	}
	if stdin != nil {
		data, err := io.ReadAll(stdin)
		if err != nil {
			return "", fmt.Errorf("cannot read stdin: %w", err)
		}
		return string(data), nil
	}
	return "", errors.New("nothing to paste")
}

func cmdGet(args []string, stdout, stderr io.Writer) int {
	f, err := parseFlags(args)
	if err != nil {
		return usageFail(stderr, err)
	}
	if len(f.positional) != 1 {
		return usageFail(stderr, errors.New("get needs exactly one paste id"))
	}
	server := resolveServer(f.server)
	req, err := newRequest(http.MethodGet, server+"/raw/"+url.PathEscape(f.positional[0]), nil)
	if err != nil {
		return fail(stderr, err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fail(stderr, netError(server, err))
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK:
		if _, err := io.Copy(stdout, resp.Body); err != nil {
			// The connection died mid-body; report it like any other
			// network failure instead of leaking stdlib error text.
			return fail(stderr, netError(server, err))
		}
		return 0
	case http.StatusNotFound:
		return fail(stderr, errors.New("paste not found"))
	case http.StatusTooManyRequests:
		return fail(stderr, errors.New("rate limited, try again in a minute"))
	default:
		return fail(stderr, fmt.Errorf("server returned %d", resp.StatusCode))
	}
}

func cmdCheck(args []string, stdout, stderr io.Writer) int {
	f, err := parseFlags(args)
	if err != nil {
		return usageFail(stderr, err)
	}
	if len(f.positional) != 1 {
		return usageFail(stderr, errors.New("check needs exactly one paste id"))
	}
	server := resolveServer(f.server)
	req, err := newRequest(http.MethodGet, server+"/check/"+url.PathEscape(f.positional[0]), nil)
	if err != nil {
		return fail(stderr, err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fail(stderr, netError(server, err))
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusTooManyRequests {
		return fail(stderr, errors.New("rate limited, try again in a minute"))
	}
	if resp.StatusCode != http.StatusOK {
		return fail(stderr, fmt.Errorf("server returned %d", resp.StatusCode))
	}
	payload, err := io.ReadAll(resp.Body)
	if err != nil {
		// The connection died mid-body; report it like any other
		// network failure instead of leaking stdlib error text.
		return fail(stderr, netError(server, err))
	}
	var out struct {
		Available bool   `json:"available"`
		Reason    string `json:"reason"`
	}
	if err := json.Unmarshal(payload, &out); err != nil {
		return fail(stderr, errors.New("invalid response from server"))
	}
	if out.Available {
		fmt.Fprintln(stdout, "available")
		return 0
	}
	switch out.Reason {
	case "invalid":
		fmt.Fprintln(stdout, "invalid id")
	case "taken", "":
		fmt.Fprintln(stdout, "taken")
	default:
		fmt.Fprintln(stdout, out.Reason)
	}
	return 1
}
