#!/usr/bin/env node
// cpaste command line entry point; the implementation lives in src/cli.js.
import { run } from '../src/cli.js';

process.exitCode = await run(process.argv.slice(2));
