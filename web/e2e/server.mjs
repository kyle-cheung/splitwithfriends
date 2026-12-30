// Runs the real server for the e2e suite: the web/dist you built, a throwaway database, its own port.
// It never builds web/dist. A stale one fails loudly instead of quietly testing yesterday's code.
import { execFileSync, spawn } from 'node:child_process';
import { mkdtempSync, readdirSync, rmSync, statSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';

const web = fileURLToPath(new URL('..', import.meta.url));
const repo = fileURLToPath(new URL('../..', import.meta.url));

function newestChange(path) {
  const stat = statSync(path);
  if (!stat.isDirectory()) return stat.mtimeMs;
  return Math.max(...readdirSync(path).map((name) => newestChange(join(path, name))));
}

function distProblem() {
  let built;
  try {
    built = statSync(join(web, 'dist/index.html')).mtimeMs;
  } catch {
    return 'web/dist is missing';
  }
  const sources = ['src', 'public', 'index.html'].map((name) => newestChange(join(web, name)));
  return Math.max(...sources) > built ? 'web/dist is older than web/src' : null;
}

const problem = distProblem();
if (problem) {
  console.error(`\n${problem}. Run \`npm run build\` in web/ first.\n`);
  process.exit(1);
}

const dir = mkdtempSync(join(tmpdir(), 'receipt-club-e2e-'));
process.on('exit', () => rmSync(dir, { recursive: true, force: true }));
const binary = join(dir, 'server');
execFileSync('go', ['build', '-o', binary, './cmd/server'], { cwd: repo, stdio: 'inherit' });

const server = spawn(binary, {
  cwd: dir,
  stdio: ['ignore', 'ignore', 'inherit'],
  env: {
    PATH: process.env.PATH,
    HOME: process.env.HOME,
    PORT: process.env.E2E_PORT,
    DB_PATH: join(dir, 'e2e.db'),
    FX_DISABLED: 'true',
    RECEIPT_AI_PROVIDER: 'mock',
    TRUST_PROXY_HEADERS: 'xff', // Each test sends its own address, so rate limits don't add up across the suite.
  },
});
server.on('exit', (code) => process.exit(code ?? 0));
for (const signal of ['SIGTERM', 'SIGINT']) process.on(signal, () => server.kill(signal));
