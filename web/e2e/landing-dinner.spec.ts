/**
 * The Friday dinner demo (kata p3j3, aqfk): scan the sample receipt, tap who had what, Add expense, then Balances.
 * The demo's camera is a bundled sample. It must never reach the API, the visitor's camera or their files.
 */
import type { Locator, Page } from '@playwright/test';
import { expect, test } from './fixtures';

const phoneScreen = (page: Page) => page.locator('.phone-screen');
const playing = (page: Page) => page.locator('.phone-frame.is-playing');
const camera = (page: Page) => phoneScreen(page).getByRole('dialog', { name: 'Scan receipt' });
const receipt = (page: Page) => phoneScreen(page).getByRole('dialog', { name: 'Trattoria Rosa' });
const share = (page: Page, name: string) =>
  receipt(page).locator('.ei-person').filter({ hasText: name }).locator('.ei-amt');
const claim = (page: Page, item: string, who: string) =>
  receipt(page).locator('[data-demo^="ei-item-"]').filter({ hasText: item }).locator(`[data-demo="ei-claim-${who}"]`);
const finalize = (page: Page) => receipt(page).locator('[data-demo="ei-finalize"]');
const rows = (page: Page) => phoneScreen(page).locator('.phone-list [data-demo^="expense-card-"]');
const balances = (page: Page) => phoneScreen(page).getByRole('dialog', { name: 'Group balances' });
const member = (page: Page, id: string) => phoneScreen(page).locator(`[data-demo="bp-member-${id}"]`);

interface Leaks {
  api: string[];
  fileChoosers: number;
}

/**
 * Opens the landing page with the camera stubbed to count calls, then records every `/api/` request and file
 * picker from the moment it has loaded: the app shell itself asks who is signed in.
 */
async function openLanding(page: Page): Promise<Leaks> {
  await page.addInitScript(() => {
    const w = window as unknown as { __cameraCalls: number };
    w.__cameraCalls = 0;
    const getUserMedia = async () => {
      w.__cameraCalls += 1;
      throw new DOMException('Blocked by the test', 'NotAllowedError');
    };
    if (navigator.mediaDevices) navigator.mediaDevices.getUserMedia = getUserMedia;
    else Object.defineProperty(navigator, 'mediaDevices', { value: { getUserMedia }, configurable: true });
  });
  await page.goto('/');
  await page.waitForLoadState('networkidle');
  const leaks: Leaks = { api: [], fileChoosers: 0 };
  page.on('request', (req) => {
    if (new URL(req.url()).pathname.startsWith('/api/')) leaks.api.push(`${req.method()} ${req.url()}`);
  });
  page.on('filechooser', () => (leaks.fileChoosers += 1));
  await phoneScreen(page).scrollIntoViewIfNeeded();
  return leaks;
}

async function expectNoLeaks(page: Page, leaks: Leaks): Promise<void> {
  expect(leaks.api, 'API calls').toEqual([]);
  expect(leaks.fileChoosers, 'file pickers').toBe(0);
  expect(await page.evaluate(() => (window as unknown as { __cameraCalls: number }).__cameraCalls)).toBe(0);
  expect(await page.evaluate(() => localStorage.getItem('swf_scan_photo_sent'))).toBeNull();
}

async function box(target: Locator): Promise<{ x: number; y: number; width: number; height: number }> {
  const found = await target.boundingBox();
  expect(found, 'element has a box').not.toBeNull();
  return found!;
}

async function expectInsidePhone(page: Page, target: Locator): Promise<void> {
  await expect
    .poll(async () => {
      const [inner, outer] = [await box(target), await box(phoneScreen(page))];
      return (
        inner.x >= outer.x - 1 &&
        inner.y >= outer.y - 1 &&
        inner.x + inner.width <= outer.x + outer.width + 1 &&
        inner.y + inner.height <= outer.y + outer.height + 1
      );
    }, { message: 'rests inside the phone' })
    .toBe(true);
}

const VIEWPORTS = [
  { name: '393px', use: { viewport: { width: 393, height: 852 } } },
  { name: '360px', use: { viewport: { width: 360, height: 780 } } },
  {
    name: 'desktop',
    use: { viewport: { width: 1280, height: 800 }, isMobile: false, hasTouch: false, deviceScaleFactor: 1 },
  },
] as const;

for (const { name, use } of VIEWPORTS) {
  test.describe(`at ${name}`, () => {
    test.use(use);

    test('plays: scan the receipt, tap who had what, Add expense, then Balances', async ({ page }) => {
      test.setTimeout(60_000);
      const leaks = await openLanding(page);
      const historyBefore = await page.evaluate(() => history.length);

      // A clean group: the receipt is the whole story
      await expect(phoneScreen(page).locator('.phone-gh-name')).toHaveText('Friday dinner');
      await expect(phoneScreen(page).locator('.phone-gh')).toContainText('You, Carol, Bahja, Kat');
      await expect(rows(page)).toHaveCount(0);

      await expect(camera(page)).toBeVisible({ timeout: 20_000 });
      await expect(camera(page).getByText('Sample receipt', { exact: true })).toBeVisible();
      await expect(camera(page)).toContainText('Sangria pitcher');
      await expect(camera(page)).toContainText(/Subtotal\s*90\.00/);
      await expect(camera(page)).toContainText(/Total\s*117\.00/);
      await expect(camera(page)).not.toContainText('Truffle gnocchi');
      await expectInsidePhone(page, camera(page));

      await expect(receipt(page)).toBeVisible({ timeout: 10_000 });
      await expect(camera(page)).toBeHidden();
      await expect(share(page, 'Unclaimed')).toHaveText('$117.00');
      // Still a draft: nothing in the list until Add expense
      await expect(rows(page)).toHaveCount(0);
      // First claim must visually land on Rigatoni's YO button (after the sheet finishes sliding up), never Margherita
      const rigatoniYou = claim(page, 'Rigatoni', 'm-you');
      const pizzaCarol = claim(page, 'Margherita pizza', 'm-carol');
      await expect(rigatoniYou).toHaveAttribute('aria-pressed', 'true', { timeout: 10_000 });
      await expect(pizzaCarol).toHaveAttribute('aria-pressed', 'false');
      // Totals follow each tap, from the real split math: Rigatoni is yours, Carol and Kat split the pizza,
      // everyone shares the salad, and Kat skipped the pitcher
      await expect(share(page, 'Kat')).toHaveText('$22.10', { timeout: 10_000 });
      await expect(share(page, 'You')).toHaveText('$45.50', { timeout: 10_000 });
      await expect(share(page, 'Carol')).toHaveText('$32.50');
      await expect(share(page, 'Bahja')).toHaveText('$16.90');
      await expect(share(page, 'Kat')).toHaveText('$22.10');
      await expectInsidePhone(page, finalize(page));

      // Add expense closes the items onto the list, with the receipt as its only row
      await expect(receipt(page)).toBeHidden({ timeout: 10_000 });
      await expect(rows(page)).toHaveCount(1);
      await expect(rows(page).first()).toContainText('Trattoria Rosa');
      await expect(rows(page).first()).toContainText('$117.00');
      await expect(rows(page).first()).toContainText('You lent');
      await expect(rows(page).first()).toContainText('$71.50');

      // Then Balances: who owes you what. No settle step.
      await expect(balances(page)).toBeVisible({ timeout: 10_000 });
      await expect(member(page, 'm-you')).toContainText('+$71.50');
      await expect(member(page, 'm-carol')).toContainText('-$32.50');
      await expect(member(page, 'm-bahja')).toContainText('-$16.90');
      await expect(member(page, 'm-kat')).toContainText('-$22.10');
      await expect(member(page, 'm-you')).toHaveAttribute('aria-expanded', 'true', { timeout: 5_000 });
      const breakdown = phoneScreen(page).getByRole('region', { name: 'You balance breakdown' });
      for (const owed of ['$32.50', '$22.10', '$16.90']) await expect(breakdown).toContainText(owed);
      await page.waitForTimeout(500);
      await page.screenshot({ path: test.info().outputPath('dinner-rest.png') });
      await expect(phoneScreen(page).getByRole('dialog', { name: 'Record settlement' })).toHaveCount(0);

      // Then on to the next demo
      await expect(
        page.getByRole('radiogroup', { name: 'Live phone demo scenario' }).getByRole('radio', { name: /^Tokyo/ }),
      ).toHaveAttribute('aria-checked', 'true', { timeout: 15_000 });

      expect(await page.evaluate(() => history.length)).toBe(historyBefore);
      await expectNoLeaks(page, leaks);
    });
  });
}

test('after taking over, assigning items changes the totals and Add expense puts the receipt in the list', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' }); // Nothing autoplays
  const leaks = await openLanding(page);
  const historyBefore = await page.evaluate(() => history.length);

  await phoneScreen(page).locator('[data-demo="bar-scan"]').click();
  await expect(camera(page).getByText('Sample receipt', { exact: true })).toBeVisible();
  await camera(page).getByRole('button', { name: 'Take photo' }).click();
  await expect(receipt(page)).toBeVisible();
  await expect(share(page, 'Unclaimed')).toHaveText('$117.00');

  await expect(share(page, 'You')).toHaveText('$0.00');
  await claim(page, 'Margherita pizza', 'm-carol').click();
  await expect(share(page, 'Carol')).toHaveText('$31.20');
  await expect(share(page, 'Unclaimed')).toHaveText('$85.80');
  await expect(share(page, 'You')).toHaveText('$0.00');
  await claim(page, 'Margherita pizza', 'm-carol').click();
  await expect(share(page, 'Unclaimed')).toHaveText('$117.00');
  await expect(share(page, 'Carol')).not.toHaveText('$31.20');

  await finalize(page).click();
  await expect(receipt(page)).toBeHidden();
  await expect(rows(page)).toHaveCount(1);
  await expect(rows(page).first()).toContainText('Trattoria Rosa');

  // Reopening the receipt from the list shows its items again, not the plain expense view that would fetch them
  await rows(page).first().click();
  await expect(receipt(page)).toBeVisible();
  await expect(finalize(page)).toHaveCount(0);
  await expect(phoneScreen(page).getByRole('dialog', { name: 'Expense details' })).toHaveCount(0);
  await receipt(page).locator('[data-demo^="ei-item-"]').filter({ hasText: 'Sangria pitcher' }).locator('[data-demo="ei-claim-all"]').click();
  await expect(share(page, 'Carol')).toHaveText('$7.80');

  // Escape closes the items, as it does the phone's other sheets, wherever focus is
  await page.locator('.landing-wordmark').click();
  await page.keyboard.press('Escape');
  await expect(receipt(page)).toBeHidden();
  await expect(rows(page)).toHaveCount(1);

  expect(await page.evaluate(() => history.length)).toBe(historyBefore);
  await expectNoLeaks(page, leaks);
});

test('closing a scan without Add expense leaves the list as it was', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  const leaks = await openLanding(page);
  await phoneScreen(page).locator('[data-demo="bar-scan"]').click();
  await camera(page).getByRole('button', { name: 'Take photo' }).click();
  await expect(receipt(page)).toBeVisible();
  await claim(page, 'Rigatoni', 'm-kat').click();
  await expect(share(page, 'Kat')).toHaveText('$28.60');

  await receipt(page).getByRole('button', { name: 'Close' }).first().click();
  await expect(receipt(page)).toBeHidden();
  await expect(rows(page)).toHaveCount(0);
  await expectNoLeaks(page, leaks);
});

test('the camera opens the same sample receipt in every scenario', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  const leaks = await openLanding(page);
  await page.getByRole('radiogroup', { name: 'Live phone demo scenario' }).getByRole('radio', { name: 'Tokyo' }).click();
  await expect(phoneScreen(page).locator('.phone-gh-name')).toHaveText('Tokyo Trip');

  await phoneScreen(page).locator('[data-demo="bar-scan"]').click();
  await expect(camera(page).getByText('Sample receipt', { exact: true })).toBeVisible();
  await camera(page).getByRole('button', { name: 'Close camera' }).click();
  await expect(camera(page)).toBeHidden();

  await phoneScreen(page).locator('[data-demo="bar-scan"]').click();
  await camera(page).getByRole('button', { name: 'Take photo' }).click();
  await expect(receipt(page)).toBeVisible();
  await expect(share(page, 'Unclaimed')).toHaveText('$117.00');
  await expectNoLeaks(page, leaks);
});

test('a tap on the items while the demo plays hands them over', async ({ page }) => {
  test.setTimeout(60_000);
  const leaks = await openLanding(page);
  await expect(receipt(page)).toBeVisible({ timeout: 20_000 });

  // The script pauses to let the items be read before its first tap, so this lands first
  await claim(page, 'Rigatoni', 'm-kat').click();
  await expect(playing(page)).toHaveCount(0);
  await expect(page.locator('.phone-tip.is-on')).toHaveCount(0);
  await expect(share(page, 'Kat')).toHaveText('$28.60');
  await page.waitForTimeout(2_500);
  // The script stopped: nothing else got assigned, and the receipt is still a draft
  await expect(share(page, 'Kat')).toHaveText('$28.60');
  await expect(share(page, 'Unclaimed')).toHaveText('$88.40');
  await expect(finalize(page)).toBeVisible();
  await expectNoLeaks(page, leaks);
});

test('first scripted tap lands visually on Rigatoni YO, not Margherita', async ({ page }) => {
  test.setTimeout(40_000);
  const leaks = await openLanding(page);
  await expect(receipt(page)).toBeVisible({ timeout: 20_000 });

  const rigatoniYou = claim(page, 'Rigatoni', 'm-you');
  const tip = page.locator('.phone-tip');
  // Wait for the fingertip press on Rigatoni's YO button (it adds .demo-press while pressing)
  await expect(rigatoniYou).toHaveClass(/demo-press/, { timeout: 10_000 });

  const [tipBox, btnBox] = [await box(tip), await box(rigatoniYou)];
  const tipCenterY = tipBox.y + tipBox.height / 2;
  const tipCenterX = tipBox.x + tipBox.width / 2;
  expect(tipCenterX, 'fingertip X inside Rigatoni YO').toBeGreaterThanOrEqual(btnBox.x - 4);
  expect(tipCenterX, 'fingertip X inside Rigatoni YO').toBeLessThanOrEqual(btnBox.x + btnBox.width + 4);
  expect(tipCenterY, 'fingertip Y inside Rigatoni YO').toBeGreaterThanOrEqual(btnBox.y - 4);
  expect(tipCenterY, 'fingertip Y inside Rigatoni YO').toBeLessThanOrEqual(btnBox.y + btnBox.height + 4);
  await expectNoLeaks(page, leaks);
});
