import type { Locator, Page } from '@playwright/test';
import { expect, settled, sheet, test } from './fixtures';

// Tokyo trip (kata v01j, aqfk): pay in yen, convert at the fixed demo rate, settle your share in one dollar payment.
// Every number here comes out of the demo store's ledger math, not the script.

const phoneScreen = (page: Page) => page.locator('.phone-screen');
const member = (page: Page, id: string) => phoneScreen(page).locator(`[data-demo="bp-member-${id}"]`);
const expenseRow = (page: Page, title: string) =>
  phoneScreen(page).getByRole('listitem').filter({ hasText: title });
const settleDialog = (page: Page) => sheet(page, 'Record settlement');

/** Every `/api/` request from now on. The app shell asks who is signed in while loading, so start after that. */
async function recordApiCalls(page: Page): Promise<string[]> {
  await page.waitForLoadState('networkidle');
  const calls: string[] = [];
  page.on('request', (req) => {
    if (new URL(req.url()).pathname.startsWith('/api/')) calls.push(`${req.method()} ${req.url()}`);
  });
  return calls;
}

async function openDemo(page: Page, scenario: RegExp): Promise<string[]> {
  await page.goto('/');
  const calls = await recordApiCalls(page);
  await phoneScreen(page).scrollIntoViewIfNeeded();
  await page.getByRole('radiogroup', { name: 'Live phone demo scenario' }).getByRole('radio', { name: scenario }).click();
  return calls;
}

async function expectInside(inner: Locator, outer: Locator): Promise<void> {
  await settled(inner);
  const [a, b] = [(await inner.boundingBox())!, (await outer.boundingBox())!];
  expect(a.x).toBeGreaterThanOrEqual(b.x - 1);
  expect(a.y).toBeGreaterThanOrEqual(b.y - 1);
  expect(a.x + a.width).toBeLessThanOrEqual(b.x + b.width + 1);
  expect(a.y + a.height).toBeLessThanOrEqual(b.y + b.height + 1);
}

const OTHERS_AFTER_RAMEN = [
  ['m-joe', '-$0.68'],
  ['m-kat', '-$120.68'],
  ['m-eric', '-$300.68'],
  ['m-tye', '-$360.68'],
] as const;

async function expectBalancesBeforePayment(page: Page): Promise<void> {
  await expect(member(page, 'm-jacq')).toContainText('+$1,199.32');
  for (const [id, net] of OTHERS_AFTER_RAMEN) await expect(member(page, id)).toContainText(net);
  await expect(member(page, 'm-you')).toContainText('-$416.60');
}

/** You owe Jacq $416.60 and nobody else: she is the only one the trip owes. */
async function expectOneTransferToJacq(page: Page): Promise<void> {
  const breakdown = phoneScreen(page).getByRole('region', { name: 'You balance breakdown' });
  await expect(breakdown).toContainText('Jacq');
  await expect(breakdown).toContainText('$416.60');
  await expect(breakdown.locator('[data-demo^="bp-settle-"]')).toHaveCount(1);
  await expect(breakdown.locator('[data-demo="bp-settle-m-jacq"]')).toBeVisible();
}

/** Your balance is zero, so Balances drops your row; Jacq keeps what everyone else still owes her. */
async function expectSettledUp(page: Page): Promise<void> {
  await expect(phoneScreen(page).locator('.phone-toast')).toContainText('You paid Jacq $416.60');
  await expect(member(page, 'm-you')).toHaveCount(0);
  await expect(member(page, 'm-jacq')).toContainText('+$782.72');
  for (const [id, net] of OTHERS_AFTER_RAMEN) await expect(member(page, id)).toContainText(net);
}

for (const viewport of [
  { width: 360, height: 780 },
  { width: 393, height: 852 },
  { width: 1280, height: 800 },
]) {
  test.describe(`at ${viewport.width}px`, () => {
    test.use({ viewport });

    test('Tokyo plays through to one dollar payment, inside the phone, without calling the API', async ({ page }) => {
      test.setTimeout(60_000);
      const calls = await openDemo(page, /^Tokyo/);
      const phone = phoneScreen(page);
      const before = await page.evaluate(() => history.length);

      await expect(phone.locator('.phone-gh')).toContainText('You, Jacq, Joe, Kat, Eric, Tye');
      // ¥9,600 at the fixed 0.006675 rate
      await expect(phone.locator('[data-demo="qa-fx"]')).toContainText('$64.08', { timeout: 15_000 });
      await expect(phone.getByRole('textbox', { name: 'Settled amount in USD' })).toHaveValue('64.08');

      // $10.68 each, six ways
      const ramen = expenseRow(page, 'Ramen in Ebisu');
      await expect(ramen).toContainText('$64.08', { timeout: 10_000 });
      await expect(ramen).toContainText('You lent');
      await expect(ramen).toContainText('$53.40');

      await expect(phone.getByRole('dialog', { name: 'Group balances' })).toBeVisible({ timeout: 10_000 });
      await expectBalancesBeforePayment(page);
      await expectOneTransferToJacq(page);
      // Nothing was converted: every balance is already in dollars
      await expect(phone.getByText('Converted to USD')).toHaveCount(0);

      // Rendered inside the phone, not portaled to the page. The takeover test measures it at rest.
      await expect(phone.getByRole('dialog', { name: 'Record settlement' })).toBeVisible({ timeout: 10_000 });
      await expect(settleDialog(page)).toBeHidden({ timeout: 10_000 });
      await expectSettledUp(page);

      expect(await page.evaluate(() => history.length)).toBe(before);
      expect(await page.evaluate(() => getComputedStyle(document.documentElement).overflowY)).not.toBe('hidden');
      expect(
        await phone.evaluate((el) => el.closest('.phone-frame')!.contains(document.activeElement)),
        'the demo never takes focus',
      ).toBe(false);
      expect(calls).toEqual([]);
    });

    test('a visitor who takes over settles up by hand', async ({ page }) => {
      test.setTimeout(60_000);
      const calls = await openDemo(page, /^Tokyo/);
      const phone = phoneScreen(page);

      // Take over as soon as the script has added the ramen, before it opens Balances
      await expect(expenseRow(page, 'Ramen in Ebisu')).toBeVisible({ timeout: 20_000 });
      await phone.locator('.phone-gh').click();
      await expect(page.locator('.phone-frame.is-playing')).toHaveCount(0);

      const balances = phone.getByRole('dialog', { name: 'Group balances' });
      if (!(await balances.isVisible())) await phone.locator('[data-demo="bar-balances"]').click();
      await expect(balances).toBeVisible();
      await expectBalancesBeforePayment(page);
      if ((await member(page, 'm-you').getAttribute('aria-expanded')) !== 'true') {
        await member(page, 'm-you').click();
      }
      await expectOneTransferToJacq(page);
      await phone.locator('[data-demo="bp-settle-m-jacq"]').click();

      const dialog = settleDialog(page);
      await expect(dialog).toBeVisible();
      await expectInside(dialog, phone);
      await expect(dialog.getByRole('textbox', { name: /amount/i }).first()).toHaveValue('416.60');
      // Payment apps never leave the page
      await expect(dialog.locator('a[href]')).toHaveCount(0);
      await dialog.getByRole('button', { name: 'Open Venmo' }).click();
      await expect(phone.locator('.phone-toast')).toContainText('Venmo opens from the app');
      await expect(dialog).toBeVisible();

      await dialog.locator('[data-demo="settle-submit"]').click();
      await expect(dialog).toBeHidden();
      await expectSettledUp(page);
      expect(calls).toEqual([]);
    });
  });
}

// Friday dinner starts with no expenses, so there is nothing to settle until its receipt is added
test('Settle works by hand in every demo that starts with a balance', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' }); // Nothing autoplays, so the visitor has the phone
  await page.goto('/');
  const calls = await recordApiCalls(page);
  const phone = phoneScreen(page);
  await phone.scrollIntoViewIfNeeded();
  const switcher = page.getByRole('radiogroup', { name: 'Live phone demo scenario' });

  for (const [name, viewerId] of [['Tokyo', 'm-you'], ['Night out', 'm-julian']] as const) {
    const radio = switcher.getByRole('radio', { name });
    await radio.click();
    await expect(radio).toHaveAttribute('aria-checked', 'true');

    await phone.locator('[data-demo="bar-balances"]').click();
    await expect(phone.getByRole('dialog', { name: 'Group balances' })).toBeVisible();
    await member(page, viewerId).click();
    await phone.getByRole('region', { name: /balance breakdown/ }).locator('[data-demo^="bp-settle-"]').first().click();

    const dialog = settleDialog(page);
    await expect(dialog, name).toBeVisible();
    await expect(dialog.locator('a[href]')).toHaveCount(0);
    await dialog.locator('[data-demo="settle-submit"]').click();
    await expect(dialog).toBeHidden();
    await expect(phone.locator('.phone-toast')).toContainText(/paid/);

    await phone.getByRole('dialog', { name: 'Group balances' }).getByRole('button', { name: /close/i }).first().click();
    await expect(phone.getByRole('dialog', { name: 'Group balances' })).toBeHidden();
  }
  expect(calls).toEqual([]);
});
