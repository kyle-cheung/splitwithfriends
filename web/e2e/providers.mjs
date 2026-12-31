// Stands in for Resend and Turnstile's siteverify, for the server that has signup codes on.
import { createServer } from 'node:http';

const emails = [];
const usedTokens = new Set();

async function readBody(req) {
  let body = '';
  for await (const chunk of req) body += chunk;
  return body;
}

const routes = {
  'GET /healthz': () => [200, { ok: true }],

  'POST /emails': (body) => {
    const { from, to, subject, text, html } = JSON.parse(body);
    // An address starting with "fail-once" loses its first email.
    const failed = emails.some((email) => email.to === to[0]);
    emails.push({ from, to: to[0], subject, text, html });
    if (to[0].startsWith('fail-once') && !failed) return [500, { name: 'internal_server_error', message: 'Try later' }];
    return [200, { id: `email-${emails.length}` }];
  },

  // Real tokens work once, so a form that forgets to ask for a new one fails here too.
  'POST /turnstile/v0/siteverify': (body) => {
    const token = new URLSearchParams(body).get('response') ?? '';
    if (!token.startsWith('good-')) return [200, { success: false, 'error-codes': ['invalid-input-response'] }];
    if (usedTokens.has(token)) return [200, { success: false, 'error-codes': ['timeout-or-duplicate'] }];
    usedTokens.add(token);
    return [200, { success: true, action: 'signup', 'error-codes': [] }];
  },

  // For the tests: what was sent to one address, oldest first.
  'GET /sent': (_body, url) => [200, emails.filter((email) => email.to === url.searchParams.get('to'))],
};

const server = createServer(async (req, res) => {
  const url = new URL(req.url, 'http://localhost');
  const route = routes[`${req.method} ${url.pathname}`];
  const [status, body] = route ? route(await readBody(req), url) : [404, { message: 'Not found' }];
  res.writeHead(status, { 'Content-Type': 'application/json' }).end(JSON.stringify(body));
});
server.listen(Number(process.env.E2E_PROVIDERS_PORT));
for (const signal of ['SIGTERM', 'SIGINT']) process.on(signal, () => process.exit(0));
