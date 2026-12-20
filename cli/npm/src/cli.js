// cpaste command line client for the pastebin service.
//
// Stores, fetches and probes pastes over the JSON API. The server URL comes
// from --server, then the CPASTE_SERVER environment variable, then the
// default https://paste.nirbhay.me. Behavior mirrors cmd/cpaste (Go) and
// cli/python message for message; see cli-contract.md in the task spec.

import { readFileSync, statSync } from 'node:fs';
import { parseArgs } from 'node:util';

const pkg = JSON.parse(readFileSync(new URL('../package.json', import.meta.url), 'utf8'));

export const version = pkg.version;

const DEFAULT_SERVER = 'https://paste.nirbhay.me';
const TIMEOUT_MS = 15000;
let requestTimeoutMs = TIMEOUT_MS;

// setRequestTimeoutMs overrides the 15 second request timeout so tests can
// exercise the timeout path without waiting for it. Call with no argument to
// restore the contract default.
export function setRequestTimeoutMs(ms) {
  requestTimeoutMs = ms ?? TIMEOUT_MS;
}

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
`;

// fail prints a one-line error and returns exit code 1.
function fail(message) {
  process.stderr.write(`cpaste: ${message}\n`);
  return 1;
}

// usageFail reports bad command line usage: the error, then usage text.
function usageFail(message) {
  process.stderr.write(`cpaste: ${message}\n\n`);
  process.stderr.write(usage);
  return 1;
}

// normalizeParseError maps node:util parseArgs errors onto the flag error
// messages the other cpaste implementations print.
function normalizeParseError(err) {
  let match = err.message.match(/^Unknown option '([^']+)'/);
  if (match) return `unknown flag ${match[1]}`;
  match = err.message.match(/^Option '([^' ]+)[^']*' argument missing/);
  if (match) return `flag ${match[1]} needs a value`;
  return err.message;
}

// parseFlags splits args into option values and positional arguments.
// Everything after "--" is positional. Throws on unknown or valueless flags.
function parseFlags(args) {
  const parsed = parseArgs({
    args,
    allowPositionals: true,
    strict: true,
    options: {
      server: { type: 'string' },
      id: { type: 'string' },
      file: { type: 'string', short: 'f' },
    },
  });
  return {
    server: parsed.values.server ?? '',
    id: parsed.values.id ?? '',
    file: parsed.values.file ?? '',
    positional: parsed.positionals,
  };
}

// resolveServer applies the --server > CPASTE_SERVER > default precedence.
function resolveServer(flagValue) {
  const server = flagValue || process.env.CPASTE_SERVER || DEFAULT_SERVER;
  return server.replace(/\/+$/, '');
}

// netError describes a failed request in one short phrase.
function netError(server, err) {
  if (err && (err.name === 'TimeoutError' || err.name === 'AbortError')) {
    return 'request timed out';
  }
  return `could not reach ${server}`;
}

// request sends one HTTP request with the cpaste user agent and a 15 second
// timeout. fetch rejections propagate to the caller for network failures.
function request(target, options = {}) {
  return fetch(target, {
    ...options,
    headers: { 'User-Agent': `cpaste/${version}`, ...(options.headers ?? {}) },
    signal: AbortSignal.timeout(requestTimeoutMs),
  });
}

// readStream reads a stream to completion and returns it as UTF-8 text.
async function readStream(stream) {
  const chunks = [];
  for await (const chunk of stream) {
    chunks.push(Buffer.isBuffer(chunk) ? chunk : Buffer.from(String(chunk)));
  }
  return Buffer.concat(chunks).toString('utf8');
}

// pasteText picks the text source: positional args, then --file, then piped
// stdin. Returns { text } or { error }.
async function pasteText(f, getStdin) {
  if (f.positional.length > 0) {
    return { text: f.positional.join(' ') };
  }
  if (f.file) {
    try {
      const info = statSync(f.file);
      if (info.isFile() && info.size > 1024 * 1024) {
        return { error: 'paste is too large (max 1 MB)' };
      }
      return { text: readFileSync(f.file, 'utf8') };
    } catch (err) {
      return { error: `cannot read ${f.file}: ${err.message}` };
    }
  }
  const piped = await getStdin();
  if (piped === null) {
    return { error: 'nothing to paste' };
  }
  return { text: piped };
}

async function cmdSet(args, getStdin) {
  let f;
  try {
    f = parseFlags(args);
  } catch (err) {
    return usageFail(normalizeParseError(err));
  }
  const source = await pasteText(f, getStdin);
  if (source.error !== undefined) {
    return fail(source.error);
  }
  const text = source.text;
  if (text.trim() === '') {
    return fail('nothing to paste');
  }
  const server = resolveServer(f.server);
  const payload = { text };
  if (f.id) payload.id = f.id;
  let resp;
  try {
    resp = await request(`${server}/store`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(payload),
    });
  } catch (err) {
    return fail(netError(server, err));
  }
  switch (resp.status) {
    case 200: {
      let id = '';
      try {
        id = (await resp.json()).id || '';
      } catch {
        id = '';
      }
      if (!id) return fail('invalid response from server');
      process.stdout.write(`${server}/${id}\n`);
      return 0;
    }
    case 409:
      return fail('id already taken');
    case 413:
      return fail('paste is too large (max 1 MB)');
    case 429:
      return fail('rate limited, try again in a minute');
    case 400: {
      let message = 'bad request';
      try {
        const detail = (await resp.json()).error;
        if (detail) message = detail;
      } catch {
        // keep the default message
      }
      return fail(message);
    }
    default:
      return fail(`server returned ${resp.status}`);
  }
}

async function cmdGet(args) {
  let f;
  try {
    f = parseFlags(args);
  } catch (err) {
    return usageFail(normalizeParseError(err));
  }
  if (f.positional.length !== 1) {
    return usageFail('get needs exactly one paste id');
  }
  const server = resolveServer(f.server);
  let resp;
  try {
    resp = await request(`${server}/raw/${encodeURIComponent(f.positional[0])}`);
  } catch (err) {
    return fail(netError(server, err));
  }
  switch (resp.status) {
    case 200: {
      let body;
      try {
        body = await resp.arrayBuffer();
      } catch (err) {
        // The connection died while the body was being read; report it like
        // any other network failure instead of rejecting out of run().
        return fail(netError(server, err));
      }
      process.stdout.write(Buffer.from(body));
      return 0;
    }
    case 404:
      return fail('paste not found');
    case 429:
      return fail('rate limited, try again in a minute');
    default:
      return fail(`server returned ${resp.status}`);
  }
}

async function cmdCheck(args) {
  let f;
  try {
    f = parseFlags(args);
  } catch (err) {
    return usageFail(normalizeParseError(err));
  }
  if (f.positional.length !== 1) {
    return usageFail('check needs exactly one paste id');
  }
  const server = resolveServer(f.server);
  let resp;
  try {
    resp = await request(`${server}/check/${encodeURIComponent(f.positional[0])}`);
  } catch (err) {
    return fail(netError(server, err));
  }
  if (resp.status === 429) {
    return fail('rate limited, try again in a minute');
  }
  if (resp.status !== 200) {
    return fail(`server returned ${resp.status}`);
  }
  let result;
  try {
    result = await resp.json();
  } catch {
    return fail('invalid response from server');
  }
  if (result.available) {
    process.stdout.write('available\n');
    return 0;
  }
  switch (result.reason ?? '') {
    case 'invalid':
      process.stdout.write('invalid id\n');
      break;
    case 'taken':
    case '':
      process.stdout.write('taken\n');
      break;
    default:
      process.stdout.write(`${result.reason}\n`);
  }
  return 1;
}

// run dispatches one cpaste invocation and resolves to the exit code.
//
// stdin controls the piped-input source for `set`: undefined (the default)
// auto-detects a piped process.stdin via isTTY, null means no piped input,
// and a string or readable stream supplies the piped text directly.
export async function run(argv, stdin) {
  const getStdin = async () => {
    if (stdin === null) return null;
    if (typeof stdin === 'string') return stdin;
    if (stdin !== undefined) return readStream(stdin);
    if (process.stdin.isTTY) return null;
    return readStream(process.stdin);
  };
  if (argv.length === 0) {
    process.stderr.write(usage);
    return 1;
  }
  const [command, ...rest] = argv;
  switch (command) {
    case 'set':
      return cmdSet(rest, getStdin);
    case 'get':
      return cmdGet(rest);
    case 'check':
      return cmdCheck(rest);
    case '--version':
      process.stdout.write(`cpaste ${version}\n`);
      return 0;
    case '--help':
    case '-h':
      process.stdout.write(usage);
      return 0;
    default:
      return usageFail(`unknown command ${JSON.stringify(command)}`);
  }
}
