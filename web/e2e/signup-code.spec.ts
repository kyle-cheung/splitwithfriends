import type { APIRequestContext, Page } from '@playwright/test';
import { Api, expect, test as base, type SeededGroup } from './fixtures';
import { badTargets } from './hitTargets';

/** Email signup with a bot check and an emailed code, on the server that has both turned on. */

const codesURL = `http://localhost:${process.env.E2E_CODES_PORT}`;
const providersURL = `http://localhost:${process.env.E2E_PROVIDERS_PORT}`;
const TURNSTILE_SCRIPT = /^https:\/\/challenges\.cloudflare\.com\//;
const STORAGE_KEY = 'swf_pending_signup';
const PASSWORD = 'password123!';

interface FakeTurnstile {
  options: Record<string, unknown> & { callback: (token: string) => void };
  renders: number;
  removes: number;
  /** When false, no token arrives until the test calls `solve`. */
  auto: boolean;
  solve: () => void;
}
type FakeWindow = Window & { fakeTurnstile: FakeTurnstile; holdTurnstile?: boolean };

/** Cloudflare's script, as far as the app can tell. Every render and reset gives one new single-use token. */
const FAKE_SCRIPT = `
  const fake = (window.fakeTurnstile = {
    renders: 0, removes: 0, auto: !window.holdTurnstile,
    solve: () => fake.options.callback('good-' + crypto.randomUUID()),
  });
  const run = () => { if (fake.auto) setTimeout(fake.solve, 20); };
  window.turnstile = {
    render: (el, options) => { fake.renders += 1; fake.options = options; run(); return 'widget-1'; },
    reset: run,
    remove: () => { fake.removes += 1; },
  };
`;

interface Fixtures {
  /** Every request the page made for Cloudflare's script. */
  scriptLoads: string[];
}

const test = base.extend<Fixtures>({
  scriptLoads: [
    async ({ page }, use) => {
      const loads: string[] = [];
      await page.route(TURNSTILE_SCRIPT, (route) => {
        loads.push(route.request().url());
        return route.fulfill({ contentType: 'application/javascript', body: FAKE_SCRIPT });
      });
      await use(loads);
    },
    { auto: true },
  ],
});
test.use({ baseURL: codesURL });

const newEmail = (prefix = 'sam') => `${prefix}-${crypto.randomUUID()}@example.com`;
const codeInput = (page: Page) => page.getByLabel('6-digit code');
const codeHeading = (page: Page) => page.getByRole('heading', { name: 'Check your email' });
const stored = (page: Page) => page.evaluate((key) => sessionStorage.getItem(key), STORAGE_KEY);

async function emailedCodes(request: APIRequestContext, email: string): Promise<string[]> {
  const sent: { text: string }[] = await (await request.get(`${providersURL}/sent`, { params: { to: email } })).json();
  return sent.map(({ text }) => text.match(/\b\d{6}\b/)![0]);
}

async function lastCode(request: APIRequestContext, email: string): Promise<string> {
  return (await emailedCodes(request, email)).at(-1)!;
}

const wrongCode = (code: string) => String((Number(code) + 1) % 1_000_000).padStart(6, '0');

async function fillForm(page: Page, email: string): Promise<void> {
  await page.getByLabel('Your name').fill('Sam Signup');
  await page.getByLabel('Email address').fill(email);
  await page.getByLabel('Password').fill(PASSWORD);
}

const submit = (page: Page) => page.getByRole('button', { name: 'Create account' }).click();

async function reachCodeStep(page: Page, email: string): Promise<void> {
  await page.goto('/signup');
  await fillForm(page, email);
  await submit(page);
  await expect(codeHeading(page)).toBeVisible();
}

/** Holds a request's answer until the returned function is called. */
async function holdAnswer(page: Page, path: string): Promise<() => void> {
  let release = () => {};
  const released = new Promise<void>((resolve) => (release = resolve));
  await page.route(`**/api/v1${path}`, async (route) => {
    const response = await route.fetch();
    await released;
    await route.fulfill({ response });
  });
  return release;
}

async function offerGoogle(page: Page): Promise<void> {
  await page.route('**/api/v1/auth/providers', async (route) => {
    const response = await route.fetch();
    await route.fulfill({ response, json: { ...(await response.json()), google: true } });
  });
}

async function openSharedExpense(page: Page): Promise<string> {
  const path = await seedAsHost(page, async (api, group) => {
    const { id } = await api.addItemizedExpense(group, 'Night market');
    const { share_token } = await api.call<{ share_token: string }>('POST', `/expenses/${id}/share-link`, {});
    return `/e/${share_token}`;
  });
  await page.goto(path);
  await expect(page.getByText('Pho bo tai')).toBeVisible();
  return path;
}

async function enterCode(page: Page, code: string): Promise<void> {
  await codeInput(page).fill(code);
  await page.getByRole('button', { name: 'Continue', exact: true }).click();
}

/** Signs someone up through the API, makes a group, then signs out again. */
async function seedAsHost(
  page: Page,
  seed: (api: Api, group: SeededGroup) => Promise<string>,
): Promise<string> {
  const request = page.context().request;
  const api = new Api(request, codesURL);
  const email = newEmail('host');
  const { verification_id } = await api.call<{ verification_id: string }>('POST', '/auth/signup', {
    name: 'Alex Host',
    email,
    password: PASSWORD,
    turnstile_token: `good-${crypto.randomUUID()}`,
  });
  await api.call('POST', '/auth/signup/verify', { verification_id, code: await lastCode(request, email) });
  const path = await seed(api, await api.createGroup());
  await page.context().clearCookies();
  return path;
}

test('a wrong code, then the right one pasted with a space, creates the account', async ({ page, scriptLoads }) => {
  const email = newEmail();
  await reachCodeStep(page, email);
  expect(scriptLoads).toEqual(['https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit']);
  const fake = await page.evaluate(() => {
    const { options, renders, removes } = (window as unknown as FakeWindow).fakeTurnstile;
    return { action: options.action, appearance: options.appearance, sitekey: options.sitekey, renders, removes };
  });
  expect(fake).toEqual({
    action: 'signup',
    appearance: 'interaction-only',
    sitekey: 'e2e-site-key',
    renders: 1,
    removes: 1,
  });

  await expect(page.getByText(email)).toBeVisible();
  await expect(codeInput(page)).toBeFocused();
  await expect(codeInput(page)).toHaveAttribute('inputmode', 'numeric');
  await expect(codeInput(page)).toHaveAttribute('autocomplete', 'one-time-code');
  expect(await codeInput(page).evaluate((el) => parseFloat(getComputedStyle(el).fontSize))).toBeGreaterThanOrEqual(16);
  expect(await badTargets(page.locator('body'))).toEqual([]);

  const code = await lastCode(page.request, email);
  await enterCode(page, wrongCode(code));
  await expect(page.getByRole('alert')).toContainText('4 tries left');
  expect((await page.request.get('/api/v1/auth/me')).status()).toBe(401);

  await codeInput(page).evaluate((el: HTMLInputElement, text) => {
    el.focus();
    el.select();
    document.execCommand('insertText', false, text);
  }, `${code.slice(0, 3)} ${code.slice(3)}`);
  await expect(codeInput(page)).toHaveValue(code);
  await page.getByRole('button', { name: 'Continue', exact: true }).click();
  await expect(page).toHaveURL(`${codesURL}/`);
  await expect(page.getByText('Welcome, Sam Signup')).toBeVisible();
  expect(await stored(page)).toBeNull();
});

test('the default currency picked at signup is saved, and signup asks for no payout method', async ({ page }) => {
  const email = newEmail();
  await page.goto('/signup');
  await fillForm(page, email);
  await page.getByRole('button', { name: /Advanced settings/ }).click();
  await expect(page.getByText('Used for new groups you create.')).toBeVisible();
  await expect(page.getByText(/Payout method/)).toHaveCount(0);
  await expect(page.getByRole('button', { name: 'Default payment method' })).toHaveCount(0);

  await page.getByRole('button', { name: 'Default currency' }).click();
  await page.getByLabel('Filter options').fill('EUR');
  await page.getByRole('option', { name: /EUR/ }).click();
  await expect(page.getByRole('button', { name: 'Default currency' })).toContainText('EUR');
  expect(await badTargets(page.locator('form'))).toEqual([]);

  await submit(page);
  await expect(codeHeading(page)).toBeVisible();
  await enterCode(page, await lastCode(page.request, email));
  await expect(page).toHaveURL(`${codesURL}/`);
  const { user } = await (await page.request.get('/api/v1/auth/me')).json();
  expect(user.default_currency).toBe('EUR');
});

test('a reload keeps the code step, and no password is stored', async ({ page, scriptLoads }) => {
  const email = newEmail();
  await reachCodeStep(page, email);
  const saved = (await stored(page))!;
  expect(Object.keys(JSON.parse(saved)).sort()).toEqual(['email', 'expires_at', 'resend_at', 'verification_id']);
  const everything = await page.evaluate(() => JSON.stringify([{ ...sessionStorage }, { ...localStorage }]));
  expect(everything).not.toContain(PASSWORD);
  scriptLoads.length = 0;

  await page.reload();
  await expect(codeHeading(page)).toBeVisible();
  await expect(page.getByText(email)).toBeVisible();
  expect(scriptLoads, 'the code step needs no bot check').toEqual([]);
  await enterCode(page, await lastCode(page.request, email));
  await expect(page).toHaveURL(`${codesURL}/`);
});

test('resending waits for the countdown, and the old code stops working', async ({ page }) => {
  test.setTimeout(120_000); // The server really does make people wait a minute.
  const email = newEmail();
  await reachCodeStep(page, email);
  const resend = page.getByRole('button', { name: /Resend code/ });
  await expect(resend).toBeDisabled();
  await expect(resend).toHaveText(/\(0:[1-5]\d\)/);
  const before = await resend.textContent();
  await expect(resend).not.toHaveText(before!);

  await expect(resend).toBeEnabled({ timeout: 70_000 });
  await resend.click();
  await expect(page.getByRole('status').filter({ hasText: 'We sent a new code' })).toBeVisible();
  await expect(resend).toBeDisabled();

  const [first, second, ...more] = await emailedCodes(page.request, email);
  expect(more).toEqual([]);
  if (first !== second) {
    await enterCode(page, first);
    await expect(page.getByRole('alert')).toContainText('That code isn’t right');
  }
  await enterCode(page, second);
  await expect(page).toHaveURL(`${codesURL}/`);
});

test('five wrong codes ask for a new one', async ({ page }) => {
  const email = newEmail();
  await reachCodeStep(page, email);
  const wrong = wrongCode(await lastCode(page.request, email));
  for (const message of ['4 tries', '3 tries', '2 tries', '1 try', 'can’t be tried again', 'has expired']) {
    await enterCode(page, wrong);
    await expect(page.getByRole('alert')).toContainText(message);
  }
  await expect(codeHeading(page)).toBeVisible();
});

test('signing up from an invite lands back on the invite, even after a reload', async ({ page, scriptLoads }) => {
  const path = await seedAsHost(page, async (api, group) => {
    const { invite_token } = await api.call<{ invite_token: string }>('GET', `/groups/${group.id}/invites`);
    return `/join/${invite_token}`;
  });
  await page.goto(path);
  await expect(page.getByLabel('Email address')).toBeVisible();
  await page.waitForLoadState('networkidle');
  expect(scriptLoads, 'opening an invite tells Cloudflare nothing').toEqual([]);

  const email = newEmail();
  await fillForm(page, email);
  await submit(page);
  await expect(codeHeading(page)).toBeVisible();
  await page.reload();
  await expect(codeHeading(page)).toBeVisible();
  expect(await badTargets(page.locator('body'))).toEqual([]);

  await enterCode(page, await lastCode(page.request, email));
  await expect(page.getByLabel('Display name')).toHaveValue('Sam Signup');
  await expect(page).toHaveURL(new RegExp(`${path}$`));
  await page.getByRole('button', { name: 'Join group' }).click();
  await expect(page).toHaveURL(`${codesURL}/`);
});

test('signing up from a shared expense lands back on it, even after a reload', async ({ page, scriptLoads }) => {
  const path = await openSharedExpense(page);
  expect(scriptLoads).toEqual([]);

  const email = newEmail();
  await page.getByRole('tab', { name: 'Create account' }).click();
  await fillForm(page, email);
  await submit(page);
  await expect(codeHeading(page)).toBeVisible();
  await page.reload();
  await expect(codeHeading(page)).toBeVisible();
  expect(await badTargets(page.locator('body'))).toEqual([]);

  await enterCode(page, await lastCode(page.request, email));
  await expect(page.getByText('Who are you?')).toBeVisible();
  await expect(page).toHaveURL(new RegExp(`${path}$`));
  expect(await stored(page)).toBeNull();
});

test('a taken email, then another one, gets a fresh bot check token', async ({ page }) => {
  const taken = newEmail();
  await reachCodeStep(page, taken);
  await enterCode(page, await lastCode(page.request, taken));
  await expect(page).toHaveURL(`${codesURL}/`);
  await page.context().clearCookies();

  await page.goto('/signup');
  await fillForm(page, taken);
  await submit(page);
  await expect(page.getByRole('alert')).toContainText('already exists');
  await page.getByLabel('Email address').fill(newEmail());
  await submit(page);
  await expect(codeHeading(page)).toBeVisible();
});

test('an email that fails to send can be retried straight away', async ({ page }) => {
  await page.goto('/signup');
  await fillForm(page, newEmail('fail-once'));
  await submit(page);
  await expect(page.getByRole('alert')).toContainText('couldn’t email your code');
  await submit(page);
  await expect(codeHeading(page)).toBeVisible();
});

test('using a different email keeps what was typed', async ({ page }) => {
  const email = newEmail();
  await reachCodeStep(page, email);
  await page.getByRole('button', { name: 'Use a different email' }).click();
  await expect(page.getByLabel('Your name')).toHaveValue('Sam Signup');
  await expect(page.getByLabel('Email address')).toHaveValue(email);
  await expect(page.getByLabel('Password')).toHaveValue(PASSWORD);
  expect(await stored(page)).toBeNull();
  await page.getByLabel('Email address').fill(newEmail());
  await submit(page);
  await expect(codeHeading(page)).toBeVisible();
});

test('logging in instead is always possible, and drops the unfinished signup', async ({ page }) => {
  const existing = newEmail('existing');
  await reachCodeStep(page, existing);
  await enterCode(page, await lastCode(page.request, existing));
  await expect(page).toHaveURL(`${codesURL}/`);
  await page.context().clearCookies();

  await reachCodeStep(page, newEmail());
  await page.goto('/login');
  await expect(codeHeading(page)).toBeVisible();
  await page.getByRole('button', { name: 'Log in' }).click();
  await page.getByLabel('Email address').fill(existing);
  await page.getByLabel('Password').fill(PASSWORD);
  await page.getByRole('button', { name: 'Log in', exact: true }).click();
  await expect(page.getByText('Signed in as Sam Signup')).toBeVisible();
  expect(await stored(page)).toBeNull();
});

test('a signup the server no longer knows goes back to the form', async ({ page }) => {
  await page.goto('/privacy');
  const later = new Date(Date.now() + 5 * 60_000).toISOString();
  const pending = { verification_id: 'vrf_unknown', email: 'gone@example.com', expires_at: later, resend_at: later };
  await page.evaluate(([key, value]) => sessionStorage.setItem(key, value), [STORAGE_KEY, JSON.stringify(pending)]);
  await page.goto('/signup');
  await enterCode(page, '123456');
  await expect(page.getByRole('alert')).toContainText('Please sign up again');
  await expect(page.getByLabel('Email address')).toHaveValue('gone@example.com');
  expect(await stored(page)).toBeNull();
});

test('old or unreadable saved signups are ignored', async ({ page }) => {
  const old = new Date(Date.now() - 51 * 60_000).toISOString();
  const values = [
    JSON.stringify({ verification_id: 'vrf_old', email: 'old@example.com', expires_at: old, resend_at: old }),
    JSON.stringify({ verification_id: 'vrf_bad', email: 'bad@example.com', expires_at: 'soon', resend_at: 'soon' }),
    '{"verification_id":',
  ];
  await page.goto('/privacy');
  for (const value of values) {
    await page.evaluate(([key, saved]) => sessionStorage.setItem(key, saved), [STORAGE_KEY, value]);
    await page.goto('/signup');
    await expect(page.getByLabel('Your name')).toBeVisible();
    await expect(codeHeading(page)).toBeHidden();
    expect(await stored(page)).toBeNull();
  }
});

test('blocked storage does not stop a signup', async ({ page }) => {
  await page.addInitScript(() => {
    Object.defineProperty(window, 'sessionStorage', {
      get: () => {
        throw new DOMException('Blocked', 'SecurityError');
      },
    });
  });
  const email = newEmail();
  await reachCodeStep(page, email);
  await enterCode(page, await lastCode(page.request, email));
  await expect(page).toHaveURL(`${codesURL}/`);
});

test('submitting before the bot check finishes waits for it', async ({ page }) => {
  await page.addInitScript(() => ((window as unknown as FakeWindow).holdTurnstile = true));
  await page.goto('/signup');
  await fillForm(page, newEmail());
  await submit(page);
  await expect(page.getByRole('button', { name: 'Creating account…' })).toBeDisabled();
  await page.evaluate(() => (window as unknown as FakeWindow).fakeTurnstile.solve());
  await expect(codeHeading(page)).toBeVisible();
});

test('a bot check that never finishes gives up with a message', async ({ page }) => {
  await page.clock.install();
  await page.addInitScript(() => ((window as unknown as FakeWindow).holdTurnstile = true));
  await page.goto('/signup');
  await fillForm(page, newEmail());
  await submit(page);
  await expect(page.getByRole('button', { name: 'Creating account…' })).toBeVisible();
  await page.clock.runFor(21_000);
  await expect(page.getByRole('alert')).toContainText('took too long');
  await expect(page.getByRole('button', { name: 'Create account' })).toBeEnabled();
});

test('an expired token is not sent', async ({ page }) => {
  await page.goto('/signup');
  await fillForm(page, newEmail());
  await page.waitForFunction(() => (window as unknown as FakeWindow).fakeTurnstile?.renders === 1);
  await page.waitForTimeout(100);
  await page.evaluate(() => {
    const { options } = (window as unknown as FakeWindow).fakeTurnstile;
    options.callback('expired-token');
    (options['expired-callback'] as () => void)();
  });
  await submit(page);
  await expect(page.getByRole('button', { name: 'Creating account…' })).toBeVisible();
  await page.evaluate(() => (window as unknown as FakeWindow).fakeTurnstile.solve());
  await expect(codeHeading(page)).toBeVisible();
});

test('a bot check that fails says so, and the next try can pass', async ({ page }) => {
  await page.addInitScript(() => ((window as unknown as FakeWindow).holdTurnstile = true));
  await page.goto('/signup');
  await fillForm(page, newEmail());
  await submit(page);
  await page.evaluate(() => {
    const { options } = (window as unknown as FakeWindow).fakeTurnstile;
    (options['error-callback'] as (code: string) => boolean)('300030');
  });
  await expect(page.getByRole('alert')).toContainText('didn’t go through');
  await submit(page);
  await page.evaluate(() => (window as unknown as FakeWindow).fakeTurnstile.solve());
  await expect(codeHeading(page)).toBeVisible();
});

for (const google of [false, true]) {
  test(`a blocked bot check explains itself and can be retried, Google ${google ? 'on' : 'off'}`, async ({ page }) => {
    if (google) await offerGoogle(page);
    await page.route(TURNSTILE_SCRIPT, (route) => route.abort('blockedbyclient'));
    await page.goto('/signup');
    if (google) await page.getByRole('button', { name: 'Continue with email' }).click();
    await fillForm(page, newEmail());
    await submit(page);
    const alert = page.getByRole('alert');
    await expect(alert).toContainText('ad blocker');
    if (google) await expect(alert).toContainText('Continue with Google');
    else await expect(alert).not.toContainText('Google');

    await page.unroute(TURNSTILE_SCRIPT);
    await page.route(TURNSTILE_SCRIPT, (route) =>
      route.fulfill({ contentType: 'application/javascript', body: FAKE_SCRIPT }),
    );
    await submit(page);
    await expect(codeHeading(page)).toBeVisible();
  });
}

for (const where of ['signup', 'shared expense']) {
  test(`you can't switch to logging in while a code is being checked, ${where}`, async ({ page }) => {
    const email = newEmail();
    if (where === 'signup') {
      await reachCodeStep(page, email);
    } else {
      await openSharedExpense(page);
      await page.getByRole('tab', { name: 'Create account' }).click();
      await fillForm(page, email);
      await submit(page);
      await expect(codeHeading(page)).toBeVisible();
    }
    const logIn =
      where === 'signup'
        ? page.getByRole('button', { name: 'Log in' })
        : page.getByRole('tab', { name: 'Sign in' });
    await expect(logIn).toBeEnabled();

    const release = await holdAnswer(page, '/auth/signup/verify');
    await enterCode(page, wrongCode(await lastCode(page.request, email)));
    await expect(page.getByRole('button', { name: 'Checking…' })).toBeVisible();
    await expect(logIn).toBeDisabled();
    release();
    await expect(page.getByRole('alert')).toContainText('4 tries left');
    await expect(logIn).toBeEnabled();
  });
}

test('a code emailed after switching to log in is still there after a reload', async ({ page }) => {
  const email = newEmail();
  const release = await holdAnswer(page, '/auth/signup');
  await page.goto('/signup');
  await fillForm(page, email);
  await submit(page);
  await expect.poll(() => emailedCodes(page.request, email)).toHaveLength(1);
  await page.getByRole('button', { name: 'Log in' }).click();
  const answered = page.waitForResponse('**/api/v1/auth/signup');
  release();
  await answered;
  await expect(page.getByRole('button', { name: 'Log in', exact: true })).toBeEnabled();
  await expect(codeHeading(page)).toBeHidden();

  await page.reload();
  await expect(codeHeading(page)).toBeVisible();
  await enterCode(page, await lastCode(page.request, email));
  await expect(page).toHaveURL(`${codesURL}/`);
});

test('a shared expense tells Cloudflare nothing until someone uses the email form', async ({ page, scriptLoads }) => {
  await offerGoogle(page);
  await openSharedExpense(page);
  await page.getByRole('tab', { name: 'Create account' }).click();
  await expect(page.getByLabel('Your name')).toBeVisible();
  // Tapping an item sends focus to the form, which isn't the person choosing email.
  await page.getByText('Pho bo tai').click();
  await expect(page.getByLabel('Your name')).toBeFocused();
  await page.waitForTimeout(300);
  expect(scriptLoads).toEqual([]);

  await fillForm(page, newEmail());
  await expect.poll(() => scriptLoads.length).toBe(1);
  await submit(page);
  await expect(codeHeading(page)).toBeVisible();
});

test('a signup started from the login page reopens on its code after a reload', async ({ page }) => {
  const email = newEmail();
  await page.goto('/login');
  await page.getByRole('button', { name: 'Sign up' }).click();
  await fillForm(page, email);
  await submit(page);
  await expect(codeHeading(page)).toBeVisible();
  await page.reload();
  await expect(page).toHaveURL(/\/login$/);
  await expect(codeHeading(page)).toBeVisible();

  await page.getByRole('button', { name: 'Log in' }).click();
  await expect(page.getByRole('heading', { name: 'Log in to Receipt Club' })).toBeVisible();
});

test('a challenge already showing at submit is not cut short', async ({ page }) => {
  await page.clock.install();
  await page.addInitScript(() => ((window as unknown as FakeWindow).holdTurnstile = true));
  await page.goto('/signup');
  await fillForm(page, newEmail());
  await page.waitForFunction(() => (window as unknown as FakeWindow).fakeTurnstile?.renders === 1);
  const fire = (name: string) =>
    page.evaluate((key) => {
      ((window as unknown as FakeWindow).fakeTurnstile.options[key] as () => void)();
    }, name);
  await fire('before-interactive-callback');
  await submit(page);
  await expect(page.getByRole('button', { name: 'Creating account…' })).toBeVisible();
  await page.clock.runFor(60_000);
  await expect(page.getByRole('alert')).toBeHidden();
  await expect(page.getByRole('button', { name: 'Creating account…' })).toBeVisible();

  // Once it's over, our own limit applies again.
  await fire('after-interactive-callback');
  await page.clock.runFor(21_000);
  await expect(page.getByRole('alert')).toContainText('took too long');
});
