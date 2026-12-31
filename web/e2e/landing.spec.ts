import type { Locator, Page } from '@playwright/test';
import { expect, settled, sheet, test } from './fixtures';

const phoneScreen = (page: Page) => page.locator('.phone-screen');
const playing = (page: Page) => page.locator('.phone-frame.is-playing');
const groupName = (page: Page) => phoneScreen(page).locator('.phone-gh-name');
const listRow = (page: Page, title: string) =>
  phoneScreen(page).locator('.phone-list').getByText(title).filter({ visible: true }).first();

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

  await expect(groupName(page)).toHaveText('Friday dinners');
  await expect(listRow(page, 'Trattoria Rosa')).toBeAttached({ timeout: 30_000 });
  await expect(phoneScreen(page).getByRole('dialog', { name: 'Group balances' })).toBeVisible({ timeout: 10_000 });
  await expect(phoneScreen(page).locator('[data-demo="bp-member-m-you"][aria-expanded="true"]')).toBeVisible();

  await expect(groupName(page)).toHaveText('Tokyo Trip', { timeout: 20_000 });
  await expect(listRow(page, 'Ramen in Ebisu')).toBeAttached({ timeout: 30_000 });

  await expect(groupName(page)).toHaveText('Night Out Downtown', { timeout: 30_000 });
  await expect(listRow(page, 'Nightcap')).toBeAttached({ timeout: 30_000 });

  await expect(groupName(page)).toHaveText('Friday dinners', { timeout: 30_000 });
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
    await expect(sheet(page, 'New expense')).toBeVisible({ timeout: 20_000 });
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
for (const [width, labels] of [
  [320, SWITCHER_LABELS],
  [360, SWITCHER_LABELS],
  [393, SWITCHER_LABELS],
  [1280, ['Friday dinner', 'Tokyo trip', 'Night out']],
] as const) {
  test(`the scenario switcher fits at ${width}px`, async ({ page }) => {
    await page.setViewportSize({ width, height: width > 960 ? 800 : 740 });
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await page.goto('/');
    const radios = page.getByRole('radiogroup', { name: 'Live phone demo scenario' }).getByRole('radio');
    await expect(radios).toHaveText([...labels]);
    await expect(radios.first()).toHaveAttribute('aria-checked', 'true');

    const controls = await box(page.locator('.landing-controls'));
    expect(controls.x).toBeGreaterThanOrEqual(0);
    expect(controls.x + controls.width).toBeLessThanOrEqual(width);
    const clipped = await radios.evaluateAll((els) =>
      els.filter((el) => el.scrollWidth > el.clientWidth).map((el) => el.textContent?.trim()),
    );
    expect(clipped, 'labels cut off').toEqual([]);
    expect(await page.evaluate(() => document.documentElement.scrollWidth - innerWidth)).toBeLessThanOrEqual(0);
  });
}

test('under reduced motion nothing plays and the first scenario rests on its list', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.goto('/');
  await phoneScreen(page).scrollIntoViewIfNeeded();
  await page.waitForTimeout(2_500);
  await expect(playing(page)).toHaveCount(0);
  await expect(page.locator('.phone-tip.is-on')).toHaveCount(0);
  await expect(sheet(page, 'New expense')).toHaveCount(0);
  await expect(groupName(page)).toHaveText('Friday dinners');
  await expect(listRow(page, 'Thai place')).toBeVisible();
});

test('tapping the phone while it plays hands it over where it was', async ({ page }) => {
  await page.goto('/');
  await phoneScreen(page).scrollIntoViewIfNeeded();
  const composer = sheet(page, 'New expense');
  const title = composer.locator('[data-demo="qa-title"]');
  await expect(title).toHaveValue(/T/, { timeout: 20_000 });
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

  // The script waits a moment before its first tap, so this lands first
  await phone.locator('[data-demo="bar-balances"]').click();
  await expect(playing(page)).toHaveCount(0);
  const balances = phone.getByRole('dialog', { name: 'Group balances' });
  await balances.locator('[data-demo="bp-member-m-you"]').click();
  await balances.locator('[data-demo="bp-settle-m-maya"]').click();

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
  await expect(phone.locator('.phone-toast')).toContainText('You paid Maya $15.00');
  expect(await page.evaluate(() => history.length)).toBe(before);
  expect(calls).toEqual([]);
});

test("the demo's expense form opens, cancels and closes inside its phone", async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.goto('/');
  const phone = phoneScreen(page);
  await phone.scrollIntoViewIfNeeded();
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
