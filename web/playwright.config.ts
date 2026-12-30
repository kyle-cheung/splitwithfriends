import { createServer } from 'node:net';
import { defineConfig, devices } from '@playwright/test';

function freePort(): Promise<string> {
  return new Promise((resolve, reject) => {
    const probe = createServer();
    probe.once('error', reject);
    probe.listen(0, () => {
      const address = probe.address();
      probe.close(() => resolve(String(typeof address === 'object' ? address?.port : address)));
    });
  });
}

// Worker processes load this file again and inherit these, so every process agrees on the ports.
process.env.E2E_PORT ??= await freePort();
process.env.E2E_HARNESS_PORT ??= await freePort();

const appURL = `http://localhost:${process.env.E2E_PORT}`;
const harnessURL = `http://localhost:${process.env.E2E_HARNESS_PORT}`;

export default defineConfig({
  testDir: './e2e',
  outputDir: './e2e/.results',
  fullyParallel: true,
  workers: 2,
  forbidOnly: Boolean(process.env.CI),
  timeout: 45_000,
  expect: { timeout: 10_000 },
  reporter: [['list']],
  use: {
    ...devices['iPhone 14 Pro'],
    browserName: 'webkit',
    baseURL: appURL,
    trace: 'retain-on-failure',
  },
  webServer: [
    {
      command: 'node e2e/server.mjs',
      url: `${appURL}/healthz`,
      reuseExistingServer: false,
      timeout: 120_000,
      gracefulShutdown: { signal: 'SIGTERM', timeout: 5_000 },
    },
    {
      command: `npx vite --config e2e/harness/vite.config.ts --port ${process.env.E2E_HARNESS_PORT} --strictPort`,
      url: harnessURL,
      reuseExistingServer: false,
    },
  ],
});
