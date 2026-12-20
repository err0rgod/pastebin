// Tests for the cpaste CLI. Each test exercises the real fetch code against
// a real local HTTP server implementing the pastebin API contract:
// POST /store, GET /raw/<id>, GET /check/<id>. fetch is never stubbed.

import assert from 'node:assert/strict';
import { AsyncLocalStorage } from 'node:async_hooks';
import { mkdtempSync, writeFileSync } from 'node:fs';
import http from 'node:http';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { test } from 'node:test';

import { run, setRequestTimeoutMs, version } from '../src/cli.js';

// makeServer returns a minimal in-memory pastebin API. api.storeStatus and
// api.storeError force an error response from /store; api.storeMalformed,
// api.checkMalformed force a 200 with a non-JSON body; api.rawStatus and
// api.checkStatus force an error response from /raw/<id> and /check/<id>.
function makeServer() {
  const api = {
    pastes: new Map(),
    lastStoreBody: '',
    lastUA: '',
    requests: 0,
    storeStatus: 0,
    storeError: '',
    storeMalformed: false,
    rawStatus: 0,
    checkStatus: 0,
    checkMalformed: false,
  };
  const server = http.createServer((req, res) => {
    api.requests++;
    const url = new URL(req.url, 'http://localhost');
    if (url.pathname === '/store' && req.method === 'POST') {
      let body = '';
      req.on('data', (chunk) => (body += chunk));
      req.on('end', () => {
        api.lastStoreBody = body;
        api.lastUA = req.headers['user-agent'];
        res.setHeader('Content-Type', 'application/json');
        if (api.storeStatus) {
          res.writeHead(api.storeStatus);
          res.end(JSON.stringify({ error: api.storeError }));
          return;
        }
        if (api.storeMalformed) {
          res.writeHead(200);
          res.end('this is not json');
          return;
        }
        let input;
        try {
          input = JSON.parse(body);
        } catch {
          res.writeHead(400);
          res.end(JSON.stringify({ error: 'bad json' }));
          return;
        }
        const id = input.id || 'gen123';
        if (api.pastes.has(id)) {
          res.writeHead(409);
          res.end(JSON.stringify({ error: 'id already taken' }));
          return;
        }
        api.pastes.set(id, input.text);
        res.writeHead(200);
        res.end(JSON.stringify({ id }));
      });
      return;
    }
    if (url.pathname.startsWith('/raw/')) {
      if (api.rawStatus) {
        res.writeHead(api.rawStatus);
        res.end(JSON.stringify({ error: 'forced' }));
        return;
      }
      const id = decodeURIComponent(url.pathname.slice('/raw/'.length));
      if (!api.pastes.has(id)) {
        res.writeHead(404);
        res.end();
        return;
      }
      res.writeHead(200);
      res.end(api.pastes.get(id));
      return;
    }
    if (url.pathname.startsWith('/check/')) {
      res.setHeader('Content-Type', 'application/json');
      if (api.checkStatus) {
        res.writeHead(api.checkStatus);
        res.end(JSON.stringify({ error: 'forced' }));
        return;
      }
      if (api.checkMalformed) {
        res.writeHead(200);
        res.end('this is not json');
        return;
      }
      const id = decodeURIComponent(url.pathname.slice('/check/'.length));
      if (!/^[A-Za-z0-9_-]{1,64}$/.test(id)) {
        res.writeHead(200);
        res.end(JSON.stringify({ available: false, reason: 'invalid' }));
        return;
      }
      if (api.pastes.has(id)) {
        res.writeHead(200);
        res.end(JSON.stringify({ available: false, reason: 'taken' }));
        return;
      }
      res.writeHead(200);
      res.end(JSON.stringify({ available: true }));
      return;
    }
    res.writeHead(404);
    res.end();
  });
  return { server, api };
}

// startHostileServer binds a server with the given handler for network
// failure tests. All sockets are tracked and destroyed at test end so a
// stalled response never hangs teardown.
async function startHostileServer(t, handler) {
  const sockets = new Set();
  const server = http.createServer(handler);
  server.on('connection', (socket) => sockets.add(socket));
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  t.after(() => {
    for (const socket of sockets) socket.destroy();
    server.close();
  });
  return `http://127.0.0.1:${server.address().port}`;
}

// startServer binds a fresh test API on an ephemeral port for one test.
async function startServer(t) {
  const { server, api } = makeServer();
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  t.after(() => server.close());
  return { base: `http://127.0.0.1:${server.address().port}`, api };
}

// process.stdout.write and process.stderr.write are swapped so that anything
// run() prints lands in a capture buffer instead of the terminal. The node
// test runner writes its own reporter protocol to process.stdout, so the
// swap is gated on an AsyncLocalStorage context: only writes made inside the
// run() call are captured, everything else is forwarded untouched.
const capture = new AsyncLocalStorage();
const originalStdoutWrite = process.stdout.write;
const originalStderrWrite = process.stderr.write;

function swapWrite(original, stream, key) {
  return function (chunk, encoding, callback) {
    const store = capture.getStore();
    if (!store) {
      return original.call(stream, chunk, encoding, callback);
    }
    store[key] += chunk;
    const cb = typeof encoding === 'function' ? encoding : callback;
    if (cb) process.nextTick(cb);
    return true;
  };
}

process.stdout.write = swapWrite(originalStdoutWrite, process.stdout, 'stdout');
process.stderr.write = swapWrite(originalStderrWrite, process.stderr, 'stderr');

// runCLI invokes run with CPASTE_SERVER set (env overrides the target) and
// returns the exit code plus everything run wrote to stdout and stderr.
// stdin mirrors run's second parameter: null for no piped input (the
// default), a string for piped text.
async function runCLI(base, args, { stdin = null, env } = {}) {
  if (env === null) {
    delete process.env.CPASTE_SERVER;
  } else {
    process.env.CPASTE_SERVER = env ?? base;
  }
  const store = { stdout: '', stderr: '' };
  const code = await capture.run(store, () => run(args, stdin));
  return { code, stdout: store.stdout, stderr: store.stderr };
}

test('set positional text stores the joined args and prints the URL', async (t) => {
  const { base, api } = await startServer(t);
  const { code, stdout, stderr } = await runCLI(base, ['set', 'hello', 'world']);
  assert.equal(code, 0);
  assert.equal(stderr, '');
  assert.equal(stdout, `${base}/gen123\n`);
  const body = JSON.parse(api.lastStoreBody);
  assert.equal(body.text, 'hello world');
  assert.ok(!('id' in body), `unexpected id in body ${api.lastStoreBody}`);
  assert.equal(api.lastUA, `cpaste/${version}`);
});

test('set --id stores under the custom id', async (t) => {
  const { base, api } = await startServer(t);
  const { code, stdout } = await runCLI(base, ['set', '--id', 'my-notes', 'some text']);
  assert.equal(code, 0);
  assert.equal(stdout, `${base}/my-notes\n`);
  const body = JSON.parse(api.lastStoreBody);
  assert.equal(body.id, 'my-notes');
  assert.equal(body.text, 'some text');
});

test('set with a taken id exits 1 with the conflict message', async (t) => {
  const { base } = await startServer(t);
  await runCLI(base, ['set', '--id', 'taken', 'one']);
  const { code, stderr } = await runCLI(base, ['set', '--id', 'taken', 'two']);
  assert.equal(code, 1);
  assert.equal(stderr, 'cpaste: id already taken\n');
});

test('set with whitespace-only text fails without any HTTP request', async (t) => {
  const { base, api } = await startServer(t);
  const { code, stderr } = await runCLI(base, ['set', '   ']);
  assert.equal(code, 1);
  assert.equal(stderr, 'cpaste: nothing to paste\n');
  assert.equal(api.requests, 0);
});

test('set with no text source fails', async (t) => {
  const { base } = await startServer(t);
  const { code, stderr } = await runCLI(base, ['set']);
  assert.equal(code, 1);
  assert.equal(stderr, 'cpaste: nothing to paste\n');
});

test('set --file stores the file contents', async (t) => {
  const { base, api } = await startServer(t);
  const path = join(mkdtempSync(join(tmpdir(), 'cpaste-')), 'note.txt');
  writeFileSync(path, 'file contents\n');
  const { code, stderr } = await runCLI(base, ['set', '--file', path]);
  assert.equal(code, 0);
  assert.equal(stderr, '');
  const body = JSON.parse(api.lastStoreBody);
  assert.equal(body.text, 'file contents\n');
});

test('set --file rejects files over 1 MB without sending HTTP request', async (t) => {
  const { base, api } = await startServer(t);
  const path = join(mkdtempSync(join(tmpdir(), 'cpaste-')), 'big.txt');
  writeFileSync(path, 'a'.repeat(1024 * 1024 + 1));
  const { code, stderr } = await runCLI(base, ['set', '--file', path]);
  assert.equal(code, 1);
  assert.equal(stderr, 'cpaste: paste is too large (max 1 MB)\n');
  assert.equal(api.requests, 0);
});

test('set reads piped stdin', async (t) => {
  const { base, api } = await startServer(t);
  const { code, stderr } = await runCLI(base, ['set'], { stdin: 'piped text' });
  assert.equal(code, 0);
  assert.equal(stderr, '');
  const body = JSON.parse(api.lastStoreBody);
  assert.equal(body.text, 'piped text');
});

test('positional text beats --file and stdin', async (t) => {
  const { base, api } = await startServer(t);
  const path = join(mkdtempSync(join(tmpdir(), 'cpaste-')), 'note.txt');
  writeFileSync(path, 'from file');
  const { code, stderr } = await runCLI(base, ['set', 'from args', '--file', path], { stdin: 'from stdin' });
  assert.equal(code, 0);
  assert.equal(stderr, '');
  const body = JSON.parse(api.lastStoreBody);
  assert.equal(body.text, 'from args');
});

test('set maps server error statuses to contract messages', async (t) => {
  const { base, api } = await startServer(t);
  const cases = [
    [413, 'paste exceeds 1 MB', 'cpaste: paste is too large (max 1 MB)\n'],
    [429, 'too many requests', 'cpaste: rate limited, try again in a minute\n'],
    [400, 'invalid id', 'cpaste: invalid id\n'],
    [400, '', 'cpaste: bad request\n'],
    [500, 'boom', 'cpaste: server returned 500\n'],
  ];
  for (const [status, apiErr, want] of cases) {
    api.storeStatus = status;
    api.storeError = apiErr;
    const { code, stderr } = await runCLI(base, ['set', 'hello']);
    assert.equal(code, 1, `status ${status}`);
    assert.equal(stderr, want, `status ${status}`);
  }
  api.storeStatus = 0;
});

test('get prints the paste body exactly', async (t) => {
  const { base, api } = await startServer(t);
  api.pastes.set('abc', 'exact body, no trailing newline');
  const { code, stdout, stderr } = await runCLI(base, ['get', 'abc']);
  assert.equal(code, 0);
  assert.equal(stderr, '');
  assert.equal(stdout, 'exact body, no trailing newline');
});

test('get of a missing paste exits 1', async (t) => {
  const { base } = await startServer(t);
  const { code, stderr } = await runCLI(base, ['get', 'missing']);
  assert.equal(code, 1);
  assert.equal(stderr, 'cpaste: paste not found\n');
});

test('check on a free id prints available and exits 0', async (t) => {
  const { base } = await startServer(t);
  const { code, stdout } = await runCLI(base, ['check', 'fresh-id']);
  assert.equal(code, 0);
  assert.equal(stdout, 'available\n');
});

test('check on a taken id prints taken and exits 1', async (t) => {
  const { base, api } = await startServer(t);
  api.pastes.set('used', 'text');
  const { code, stdout } = await runCLI(base, ['check', 'used']);
  assert.equal(code, 1);
  assert.equal(stdout, 'taken\n');
});

test('check on an invalid id prints invalid id and exits 1', async (t) => {
  const { base } = await startServer(t);
  const { code, stdout } = await runCLI(base, ['check', 'bad id']);
  assert.equal(code, 1);
  assert.equal(stdout, 'invalid id\n');
});

test('get and check map 429 to the rate limited message', async (t) => {
  const { base, api } = await startServer(t);
  api.rawStatus = 429;
  const got = await runCLI(base, ['get', 'abc']);
  assert.equal(got.code, 1);
  assert.equal(got.stderr, 'cpaste: rate limited, try again in a minute\n');
  api.checkStatus = 429;
  const checked = await runCLI(base, ['check', 'abc']);
  assert.equal(checked.code, 1);
  assert.equal(checked.stderr, 'cpaste: rate limited, try again in a minute\n');
});

test('malformed JSON on a 200 reports invalid response from server', async (t) => {
  const { base, api } = await startServer(t);
  api.storeMalformed = true;
  const set = await runCLI(base, ['set', 'hi']);
  assert.equal(set.code, 1);
  assert.equal(set.stderr, 'cpaste: invalid response from server\n');
  api.storeMalformed = false;
  api.checkMalformed = true;
  const checked = await runCLI(base, ['check', 'abc']);
  assert.equal(checked.code, 1);
  assert.equal(checked.stderr, 'cpaste: invalid response from server\n');
});

test('connection refused reports could not reach for every subcommand', async (t) => {
  const { server } = makeServer();
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  const base = `http://127.0.0.1:${server.address().port}`;
  await new Promise((resolve) => server.close(resolve));
  for (const args of [['set', 'hi'], ['get', 'abc'], ['check', 'abc']]) {
    const { code, stderr } = await runCLI(base, args);
    assert.equal(code, 1, `args ${JSON.stringify(args)}`);
    assert.equal(stderr, `cpaste: could not reach ${base}\n`, `args ${JSON.stringify(args)}`);
  }
});

test('a stalled response reports request timed out for every subcommand', async (t) => {
  const base = await startHostileServer(t, (req) => {
    req.resume(); // accept the request, never respond
  });
  setRequestTimeoutMs(300);
  t.after(() => setRequestTimeoutMs());
  for (const args of [['set', 'hi'], ['get', 'abc'], ['check', 'abc']]) {
    const { code, stderr } = await runCLI(base, args);
    assert.equal(code, 1, `args ${JSON.stringify(args)}`);
    assert.equal(stderr, 'cpaste: request timed out\n', `args ${JSON.stringify(args)}`);
  }
});

test('get reports a connection that dies mid-body instead of crashing', async (t) => {
  const base = await startHostileServer(t, (req, res) => {
    req.resume();
    // Promise a 100 byte body, deliver 10 bytes, then kill the socket.
    res.writeHead(200, { 'Content-Length': 100 });
    res.write('0123456789', () => res.socket.destroy());
  });
  const { code, stdout, stderr } = await runCLI(base, ['get', 'abc']);
  assert.equal(code, 1);
  assert.equal(stdout, '');
  assert.equal(stderr, `cpaste: could not reach ${base}\n`);
});

test('--server flag beats CPASTE_SERVER, trailing slashes are stripped', async (t) => {
  const flag = await startServer(t);
  const env = await startServer(t);
  const envWithSlash = `${env.base}/`;
  const first = await runCLI(env.base, ['set', '--server', flag.base, 'hi'], { env: envWithSlash });
  assert.equal(first.code, 0);
  assert.equal(first.stderr, '');
  assert.equal(flag.api.requests, 1);
  assert.equal(env.api.requests, 0);
  // Env-only resolution strips the trailing slash.
  const second = await runCLI(env.base, ['set', 'hi'], { env: envWithSlash });
  assert.equal(second.code, 0);
  assert.equal(second.stdout, `${env.base}/gen123\n`);
});

test('--version prints the package version', async (t) => {
  const { base } = await startServer(t);
  const { code, stdout } = await runCLI(base, ['--version']);
  assert.equal(code, 0);
  assert.equal(stdout, `cpaste ${version}\n`);
});

test('--help prints usage; bad usage exits 1 with usage on stderr', async (t) => {
  const { base } = await startServer(t);
  for (const flag of ['--help', '-h']) {
    const help = await runCLI(base, [flag]);
    assert.equal(help.code, 0);
    assert.ok(help.stdout.includes('cpaste set'), help.stdout);
  }
  // --help after a subcommand is an unknown flag (matches Go and Python).
  for (const args of [['nope'], ['set', '--bogus'], ['set', '--help'], ['get'], []]) {
    const { code, stderr } = await runCLI(base, args);
    assert.equal(code, 1, `args ${JSON.stringify(args)}`);
    assert.ok(stderr.includes('Usage:'), `args ${JSON.stringify(args)}: ${stderr}`);
  }
});
