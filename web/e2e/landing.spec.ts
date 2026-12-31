import type { Locator, Page } from '@playwright/test';
import { expect, settled, sheet, test } from './fixtures';

const phoneScreen = (page: Page) => page.locator('.phone-screen');
const playing = (page: Page) => page.locator('.phone-frame.is-playing');
const groupName = (page: Page) => phoneScreen(page).locator('.phone-gh-name');
const listRow = (page: Page, title: string) =>
  phoneScreen(page).locator('.phone-list').getByText(title).filter({ visible: true }).first();
const switcher = (page: Page) => page.getByRole('radiogroup', { name: 'Live phone demo scenario' });

async function pickScenario(page: Page, name: string, group: string): Promise<void> {
  await switcher(page).getByRole('radio', { name }).click();
  await expect(groupName(page)).toHaveText(group);
}

/**
 * Every `/api/` request the page makes from now on. The demo must make none. Call it once the page has loaded:
 * the app shell itself asks who is signed in.
 */
async function recordApiCalls(page: Page): Promise<string[]> {
  await page.waitForLoadState('networkidle');
  const calls: string[] = [];
  page.on('request', (req) => {
    if (new URL(req.url()).pathname.startsWith('/api/')) calls.push(`${req.method()} ${req.url()}`);
  });
  return calls;
}

async function box(target: Locator): Promise<{ x: number; y: number; width: number; height: number }> {
  const found = await target.boundingBox();
  expect(found, 'element has a box').not.toBeNull();
  return found!;
}

test("the demo's composer stays inside its phone and leaves the page alone", async ({ page }) => {
  await page.goto('/privacy');
  await page.emulateMedia({ reducedMotion: 'reduce' }); // No autoplay to race with.
  await page.goto('/');
  const phone = phoneScreen(page);
  await phone.scrollIntoViewIfNeeded();
  const before = await page.evaluate(() => [history.length, scrollY]);
  await phone.locator('[data-demo="bar-add"]').click();
  const composer = sheet(page, 'New expense');
  await expect(composer).toBeVisible();

  const [inner, outer] = [await box(composer), await box(phone)];
  expect(inner.y).toBeGreaterThan(outer.y);
  expect(inner.y + inner.height).toBeLessThanOrEqual(outer.y + outer.height + 1);
  expect(await page.evaluate(() => getComputedStyle(document.documentElement).overflowY)).not.toBe('hidden');
  expect(await page.evaluate(() => [history.length, scrollY])).toEqual(before);

  await page.goBack({ waitUntil: 'commit' });
  await expect(page).toHaveURL(/\/privacy$/);
});

test('each scenario plays its own script, in order, then loops, without calling the API', async ({ page }) => {
  test.setTimeout(150_000);
  await page.goto('/');
  const calls = await recordApiCalls(page);
  await phoneScreen(page).scrollIntoViewIfNeeded();

  await expect(groupName(page)).toHaveText('Friday dinner');
  await expect(phoneScreen(page).locator('[data-demo="ei-finalize"]')).toBeVisible({ timeout: 30_000 });
  await expect(listRow(page, 'Trattoria Rosa')).toBeAttached({ timeout: 30_000 });
  await expect(phoneScreen(page).getByRole('dialog', { name: 'Group balances' })).toBeVisible({ timeout: 10_000 });
  await expect(phoneScreen(page).locator('[data-demo="bp-member-m-you"][aria-expanded="true"]')).toBeVisible();

  await expect(groupName(page)).toHaveText('Tokyo Trip', { timeout: 20_000 });
  await expect(listRow(page, 'Ramen in Ebisu')).toBeAttached({ timeout: 30_000 });

  await expect(groupName(page)).toHaveText('Brewskis', { timeout: 30_000 });
  await expect(listRow(page, 'Sapporo pitchers')).toBeAttached({ timeout: 30_000 });

  await expect(groupName(page)).toHaveText('Friday dinner', { timeout: 30_000 });
  expect(calls).toEqual([]);
});

test.describe('on a short phone screen', () => {
  // The demo sits below the hero copy, so its bar starts under the fold
  test.use({ viewport: { width: 393, height: 660 } });

  test('autoplay waits until the phone is on screen', async ({ page }) => {
    await page.goto('/');
    const bar = phoneScreen(page).locator('.mobile-action-bar');
    const barOnScreen = () =>
      bar.evaluate((el) => {
        const r = el.getBoundingClientRect();
        return r.top >= 0 && r.bottom <= innerHeight;
      });
    expect(await barOnScreen(), 'the bar starts below the fold').toBe(false);
    await page.waitForTimeout(2_500);
    await expect(playing(page)).toHaveCount(0);

    await bar.scrollIntoViewIfNeeded();
    await expect(playing(page)).toHaveCount(1);
    await expect(phoneScreen(page).getByRole('dialog', { name: 'Scan receipt' })).toBeVisible({ timeout: 20_000 });
  });
});

test('the "Added" toast never covers the new row', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.goto('/');
  const phone = phoneScreen(page);
  await phone.scrollIntoViewIfNeeded();
  await phone.locator('[data-demo="bar-add"]').click();
  const composer = sheet(page, 'New expense');
  await composer.locator('[data-demo="qa-title"]').fill('Gelato');
  await composer.locator('[data-demo="qa-amount"]').fill('12.00');
  await composer.locator('[data-demo="qa-submit"]').click();
  await expect(composer).toBeHidden();

  const toast = phone.locator('.phone-toast');
  await expect(toast).toContainText('Added Gelato');
  await settled(toast);
  const [t, row, bar] = [await box(toast), await box(listRow(page, 'Gelato')), await box(phone.locator('.mobile-action-bar'))];
  const overlaps = t.y < row.y + row.height && row.y < t.y + t.height;
  expect(overlaps, 'toast and new row overlap').toBe(false);
  expect(row.y + row.height, 'new row is above the action bar').toBeLessThanOrEqual(bar.y);
});

const SWITCHER_LABELS = ['Dinner', 'Tokyo', 'Night out'];
const LAYOUTS = [
  [320, 740],
  [360, 740],
  [393, 852],
  [412, 915],
  [1024, 720],
  [1120, 720],
  [1280, 656],
  [1280, 800],
  [1440, 900],
] as const;

for (const [width, height] of LAYOUTS) {
  test(`at ${width}×${height} the switcher fits within the phone and nothing overlaps the footer`, async ({ page }) => {
    await page.setViewportSize({ width, height });
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await page.goto('/');
    const radios = switcher(page).getByRole('radio');
    await expect(radios).toHaveText(SWITCHER_LABELS);
    await expect(radios.first()).toHaveAttribute('aria-checked', 'true');

    const [controls, phone, footer] = [
      await box(page.locator('.landing-controls')),
      await box(page.locator('.phone-frame')),
      await box(page.locator('.landing-legal-foot')),
    ];
    expect(controls.x).toBeGreaterThanOrEqual(0);
    expect(controls.x + controls.width).toBeLessThanOrEqual(width);
    expect(controls.width, 'switcher no wider than the phone').toBeLessThanOrEqual(phone.width + 1);
    for (const [name, b] of [['phone', phone], ['switcher', controls]] as const) {
      expect(b.y + b.height, `${name} ends above the footer`).toBeLessThanOrEqual(footer.y + 0.5);
    }
    const clipped = await radios.evaluateAll((els) =>
      els.filter((el) => el.scrollWidth > el.clientWidth).map((el) => el.textContent?.trim()),
    );
    expect(clipped, 'labels cut off').toEqual([]);
    expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBeLessThanOrEqual(0);
  });
}

test('the hero field drops its example while focused and brings it back on blur', async ({ page }) => {
  await page.goto('/');
  const field = page.getByRole('textbox', { name: /What did you spend/ });
  await expect(field).not.toHaveAttribute('placeholder', '');
  await field.focus();
  await expect(field).toHaveAttribute('placeholder', '');
  await field.blur();
  await expect(field).not.toHaveAttribute('placeholder', '');
});

test('each demo has its own ambient scene, set as soon as it is picked', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.goto('/');
  const root = page.locator('.landing-root');
  await expect(root).toHaveAttribute('data-scene', 'dinner');
  const tints: string[] = [];
  for (const [name, scene] of [['Tokyo', 'tokyo'], ['Night out', 'night'], ['Dinner', 'dinner']] as const) {
    await switcher(page).getByRole('radio', { name }).click();
    await expect(root).toHaveAttribute('data-scene', scene);
    tints.push(await root.evaluate((el) => getComputedStyle(el).getPropertyValue('--paper').trim()));
  }
  expect(new Set(tints).size, 'three different paper colours').toBe(3);
  // The route pulse runs on Tokyo and Night out only, and not at all under reduced motion
  await expect(page.locator('.map-pulse')).toHaveCount(0);
});

test('the route pulse shows on Tokyo and Night out only', async ({ page }) => {
  await page.goto('/');
  const pulse = page.locator('.map-pulse-dot');
  await expect(pulse).toHaveCount(0);
  await switcher(page).getByRole('radio', { name: 'Tokyo' }).click();
  await expect(pulse).toHaveCount(1);
  await expect(pulse).toHaveClass(/is-loop/);
  await switcher(page).getByRole('radio', { name: 'Night out' }).click();
  await expect(pulse).toHaveClass(/is-once/);
  await switcher(page).getByRole('radio', { name: 'Dinner' }).click();
  await expect(pulse).toHaveCount(0);
});

test('under reduced motion nothing plays and the first scenario rests on its list', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.goto('/');
  await phoneScreen(page).scrollIntoViewIfNeeded();
  await page.waitForTimeout(2_500);
  await expect(playing(page)).toHaveCount(0);
  await expect(page.locator('.phone-tip.is-on')).toHaveCount(0);
  await expect(sheet(page, 'New expense')).toHaveCount(0);
  await expect(groupName(page)).toHaveText('Friday dinner');
  await expect(phoneScreen(page).locator('.phone-list [data-demo^="expense-card-"]')).toHaveCount(0);
});

test('tapping the phone while it plays hands it over where it was', async ({ page }) => {
  await page.goto('/');
  await phoneScreen(page).scrollIntoViewIfNeeded();
  await pickScenario(page, 'Night out', 'Brewskis');
  const composer = sheet(page, 'New expense');
  const title = composer.locator('[data-demo="qa-title"]');
  await expect(title).toHaveValue(/S/, { timeout: 20_000 });
  await title.click();
  await expect(playing(page)).toHaveCount(0);
  await expect(page.locator('.phone-tip.is-on')).toHaveCount(0);
  const typed = await title.inputValue();
  await page.waitForTimeout(1_000);
  await expect(title).toHaveValue(typed);
  await title.fill('Takeover');
  await expect(title).toHaveValue('Takeover');
});

test('after taking over, Settle records a payment inside the phone, without calling the API', async ({ page }) => {
  await page.goto('/');
  const calls = await recordApiCalls(page);
  const phone = phoneScreen(page);
  await phone.scrollIntoViewIfNeeded();
  await expect(playing(page)).toHaveCount(1);
  const before = await page.evaluate(() => history.length);

  // On Tokyo, where you owe Jacq. The script waits a moment before its first tap, so this lands first.
  await pickScenario(page, 'Tokyo', 'Tokyo Trip');
  await phone.locator('[data-demo="bar-balances"]').click();
  await expect(playing(page)).toHaveCount(0);
  const balances = phone.getByRole('dialog', { name: 'Group balances' });
  await balances.locator('[data-demo="bp-member-m-you"]').click();
  await balances.locator('[data-demo="bp-settle-m-jacq"]').click();

  const settle = phone.getByRole('dialog', { name: 'Record settlement' });
  await expect(settle).toBeVisible();
  // Polls rather than waiting for the slide: it may not have started yet
  await expect
    .poll(async () => {
      const [inner, outer] = [await box(settle), await box(phone)];
      return inner.y > outer.y && inner.y + inner.height <= outer.y + outer.height + 1;
    }, { message: 'settle sheet rests inside the phone' })
    .toBe(true);
  expect(await page.evaluate(() => getComputedStyle(document.documentElement).overflowY)).not.toBe('hidden');
  expect(await page.evaluate(() => document.body.style.overflow)).not.toBe('hidden');

  await settle.locator('[data-demo="settle-submit"]').click();
  await expect(settle).toBeHidden();
  await expect(phone.locator('.phone-toast')).toContainText('You paid Jacq $470.00');
  expect(await page.evaluate(() => history.length)).toBe(before);
  expect(calls).toEqual([]);
});

test("the demo's expense form opens, cancels and closes inside its phone", async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.goto('/');
  const phone = phoneScreen(page);
  await phone.scrollIntoViewIfNeeded();
  await pickScenario(page, 'Night out', 'Brewskis');
  await phone.locator('.phone-list .et-mobile [role="button"], .phone-list .et-m-row').first().click();
  const detail = phone.getByRole('dialog', { name: 'Expense details' });
  await detail.getByRole('button', { name: 'Edit', exact: true }).click();
  await detail.getByRole('textbox', { name: 'Title' }).fill('Changed');
  const save = await box(detail.getByRole('button', { name: 'Save changes' }));
  const screen = await box(phone);
  expect(save.y + save.height).toBeLessThanOrEqual(screen.y + screen.height);
  await detail.locator('footer').getByRole('button', { name: 'Cancel' }).click();
  await expect(page.getByRole('alertdialog')).toHaveCount(0);
  await expect(detail.getByRole('button', { name: 'Edit', exact: true })).toBeVisible();
  await detail.getByRole('button', { name: 'Expenses' }).click();
  await expect(detail).toBeHidden();
});

test("a finger on the composer's top stops the demo; one on the list doesn't", async ({ page }) => {
  await page.goto('/');
  const phone = phoneScreen(page);
  await phone.scrollIntoViewIfNeeded();
  await pickScenario(page, 'Night out', 'Brewskis');
  await expect(sheet(page, 'New expense')).toBeVisible({ timeout: 20_000 });
  // Playwright's WebKit can't drag with touch. A drag is a touch that never becomes a click, so drop the click.
  await page.evaluate(() => window.addEventListener('click', (e) => e.stopImmediatePropagation(), true));
  await settled(sheet(page, 'New expense'));
  const [list, top] = [await box(phone), await box(sheet(page, 'New expense').getByRole('heading'))];
  await page.touchscreen.tap(list.x + list.width / 2, list.y + 60);
  await page.waitForTimeout(150);
  await expect(playing(page)).toBeVisible();
  await page.touchscreen.tap(top.x + 10, top.y + top.height / 2);
  await expect(playing(page)).toHaveCount(0);
  await expect(sheet(page, 'New expense')).toBeVisible();
});

test('pausing and pressing play resumes from where it stopped, unless the visitor took over', async ({ page }) => {
  test.setTimeout(60_000);
  await page.goto('/');
  const phone = phoneScreen(page);
  await phone.scrollIntoViewIfNeeded();
  await pickScenario(page, 'Night out', 'Brewskis');

  const composer = sheet(page, 'New expense');
  const title = composer.locator('[data-demo="qa-title"]');
  // Let the script type at least a few characters of "Sapporo pitchers", then pause
  await expect(title).toHaveValue(/^Sa/, { timeout: 20_000 });
  await page.getByRole('button', { name: 'Pause demo' }).click();
  await expect(playing(page)).toHaveCount(0);
  await expect(page.locator('.phone-tip.is-on')).toHaveCount(0);

  const pausedValue = await title.inputValue();
  await page.waitForTimeout(900);
  // Still frozen in place on the open composer
  await expect(composer).toBeVisible();
  await expect(title).toHaveValue(pausedValue);

  // Pressing Play resumes without closing the composer or clearing what was already typed
  await page.getByRole('button', { name: 'Play demo' }).click();
  await expect(playing(page)).toHaveCount(1);
  await expect(composer).toBeVisible();
  await expect(title).toHaveValue('Sapporo pitchers', { timeout: 10_000 });
  await expect(listRow(page, 'Sapporo pitchers')).toBeAttached({ timeout: 20_000 });

  // Pausing and then tapping inside the phone takes over, so Play restarts cleanly
  await pickScenario(page, 'Dinner', 'Friday dinner');
  await expect(phone.getByRole('dialog', { name: 'Trattoria Rosa' })).toBeVisible({ timeout: 20_000 });
  await page.getByRole('button', { name: 'Pause demo' }).click();
  await expect(playing(page)).toHaveCount(0);

  // Visitor taps inside the phone while paused -> takeover aborts the paused run
  await phone
    .getByRole('dialog', { name: 'Trattoria Rosa' })
    .locator('[data-demo^="ei-item-"]')
    .filter({ hasText: 'Rigatoni' })
    .locator('[data-demo="ei-claim-m-kat"]')
    .click();

  await page.getByRole('button', { name: 'Play demo' }).click();
  await expect(playing(page)).toHaveCount(1);
  // Restarted fresh: items sheet closed and camera opens again
  await expect(phone.getByRole('dialog', { name: 'Trattoria Rosa' })).toBeHidden({ timeout: 5_000 });
  await expect(phone.getByRole('dialog', { name: 'Scan receipt' })).toBeVisible({ timeout: 15_000 });
});
