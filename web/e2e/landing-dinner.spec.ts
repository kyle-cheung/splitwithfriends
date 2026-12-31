/**
 * The Friday dinner demo (kata p3j3): scan the sample receipt, tap who had what, rest on People.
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

    test('plays: scan the sample receipt, tap who had what, rest on People', async ({ page }) => {
      test.setTimeout(60_000);
      const leaks = await openLanding(page);
      const historyBefore = await page.evaluate(() => history.length);

      await expect(camera(page)).toBeVisible({ timeout: 20_000 });
      await expect(camera(page).getByText('Sample receipt', { exact: true })).toBeVisible();
      await expectInsidePhone(page, camera(page));

      await expect(receipt(page)).toBeVisible({ timeout: 10_000 });
      await expect(camera(page)).toBeHidden();
      await expect(share(page, 'You')).toHaveText('$104.00');
      // Totals follow each tap, from the real split math
      await expect(share(page, 'Maya')).toHaveText('$23.40', { timeout: 10_000 });
      await expect(share(page, 'You')).toHaveText('$39.00', { timeout: 10_000 });
      await expect(share(page, 'Maya')).toHaveText('$33.80');
      await expect(share(page, 'Theo')).toHaveText('$31.20');

      // The script ends on People, scrolled into view inside the sheet
      const people = receipt(page).locator('[data-demo="ei-people"]');
      await expect(people).toBeInViewport({ timeout: 5_000 });
      await expectInsidePhone(page, receipt(page).locator('.ei-person').last());
      await page.waitForTimeout(500);
      await page.screenshot({ path: test.info().outputPath('dinner-rest.png') });

      expect(await page.evaluate(() => history.length)).toBe(historyBefore);
      await expectNoLeaks(page, leaks);
    });
  });
}

test('after taking over, assigning and unassigning items changes the totals', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' }); // Nothing autoplays
  const leaks = await openLanding(page);
  const historyBefore = await page.evaluate(() => history.length);

  await phoneScreen(page).locator('[data-demo="bar-scan"]').click();
  await expect(camera(page).getByText('Sample receipt', { exact: true })).toBeVisible();
  await camera(page).getByRole('button', { name: 'Take photo' }).click();
  await expect(receipt(page)).toBeVisible();
  await expect(share(page, 'You')).toHaveText('$104.00');

  await claim(page, 'Margherita', 'm-maya').click();
  await expect(share(page, 'Maya')).toHaveText('$23.40');
  await expect(share(page, 'You')).toHaveText('$80.60');
  await claim(page, 'Margherita', 'm-maya').click();
  await expect(share(page, 'You')).toHaveText('$104.00');
  await expect(share(page, 'Maya')).not.toHaveText('$23.40');

  // Reopening the receipt from the list shows its items again, not the plain expense view that would fetch them
  await receipt(page).getByRole('button', { name: 'Close' }).click();
  await expect(receipt(page)).toBeHidden();
  await phoneScreen(page).locator('.phone-list').getByText('Trattoria Rosa').filter({ visible: true }).first().click();
  await expect(receipt(page)).toBeVisible();
  await expect(phoneScreen(page).getByRole('dialog', { name: 'Expense details' })).toHaveCount(0);
  await receipt(page).locator('[data-demo^="ei-item-"]').filter({ hasText: 'Calamari' }).locator('[data-demo="ei-claim-all"]').click();
  await expect(share(page, 'Maya')).toHaveText('$10.40');

  // Escape closes the items, as it does the phone's other sheets
  await receipt(page).getByRole('button', { name: 'Close' }).focus();
  await page.keyboard.press('Escape');
  await expect(receipt(page)).toBeHidden();

  expect(await page.evaluate(() => history.length)).toBe(historyBefore);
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
  await expect(share(page, 'You')).toHaveText('$104.00');
  await expectNoLeaks(page, leaks);
});

test('a tap on the items while the demo plays hands them over', async ({ page }) => {
  test.setTimeout(60_000);
  const leaks = await openLanding(page);
  await expect(receipt(page)).toBeVisible({ timeout: 20_000 });

  // The script pauses to let the items be read before its first tap, so this lands first
  await claim(page, 'Rigatoni', 'm-theo').click();
  await expect(playing(page)).toHaveCount(0);
  await expect(page.locator('.phone-tip.is-on')).toHaveCount(0);
  await expect(share(page, 'Theo')).toHaveText('$28.60');
  await page.waitForTimeout(2_500);
  // The script stopped: nothing else got assigned
  await expect(share(page, 'Theo')).toHaveText('$28.60');
  await expect(share(page, 'You')).toHaveText('$75.40');
  await expectNoLeaks(page, leaks);
});
