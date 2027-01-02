import type { Page } from '@playwright/test';
import { bar, composer, expect, openApp, test } from './fixtures';

/** Mobile camera button stages a receipt photo in the composer ($0 upload, zero AI until Items). */

const camera = (page: Page) => bar(page).getByRole('button', { name: 'Add receipt photo' });
const capture = (page: Page) => page.getByRole('dialog', { name: 'Add receipt photo' });
const scan = (page: Page) => page.getByRole('dialog', { name: 'Add items' });

test.beforeEach(async ({ page, group }) => {
  expect(group.id).toBeTruthy();
  await openApp(page);
});

test('tapping camera opens photo-only capture without AI note or auto-launching camera', async ({ page }) => {
  let choosers = 0;
  page.on('filechooser', () => (choosers += 1));
  await camera(page).click();
  await expect(capture(page).getByRole('button', { name: 'Take photo' })).toBeVisible();
  await expect(capture(page).getByRole('button', { name: 'Choose from library' })).toBeVisible();
  await expect(capture(page).locator('a[href*="/privacy"]')).toHaveCount(0);
  await page.waitForTimeout(300);
  expect(choosers).toBe(0);
});

test('photo uploads raw into composer with zero AI, then Items triggers extraction and Rescan keeps review', async ({
  page,
}) => {
  const photo = await page.screenshot();
  let scanCalls = 0;
  page.on('request', (req) => {
    if (req.url().endsWith('/api/v1/receipts/scan')) scanCalls += 1;
  });

  await camera(page).click();
  const picking = page.waitForEvent('filechooser');
  await capture(page).getByRole('button', { name: 'Choose from library' }).click();
  const uploaded = page.waitForResponse(
    (res) => res.url().endsWith('/api/v1/receipts') && res.request().method() === 'POST',
  );
  await (await picking).setFiles({ name: 'receipt.png', mimeType: 'image/png', buffer: photo });
  expect((await uploaded).status()).toBe(201);
  expect(scanCalls).toBe(0);

  // Photo is staged in the composer sheet header, ready to save as a regular expense or itemize
  await expect(composer(page)).toBeVisible();
  await expect(composer(page).getByRole('button', { name: 'View staged receipt photo' })).toBeVisible();

  // Entering Items triggers on-demand AI extraction for the staged receipt
  await composer(page).getByRole('button', { name: /^Split:/ }).click();
  const extracted = page.waitForResponse(
    (res) => /\/api\/v1\/receipts\/[^/]+\/extract$/.test(res.url()) && res.request().method() === 'POST',
  );
  await composer(page).getByRole('button', { name: 'Items', exact: true }).click();
  expect((await extracted).ok()).toBe(true);
  await expect(scan(page).getByRole('button', { name: 'Zoom' })).toBeVisible();

  // Rescan shows options without immediately triggering a file chooser.
  let choosers = 0;
  page.on('filechooser', () => (choosers += 1));
  await scan(page).getByRole('button', { name: 'Rescan' }).click();
  await expect(scan(page).getByRole('button', { name: 'Take photo' })).toBeVisible();
  await expect(scan(page).getByRole('button', { name: 'Choose from library' })).toBeVisible();
  await expect(scan(page).getByRole('button', { name: 'Back to review' })).toBeVisible();
  await page.waitForTimeout(200);
  expect(choosers).toBe(0);
  await scan(page).getByRole('button', { name: 'Back to review' }).click();
  await expect(scan(page).getByRole('button', { name: 'Rescan' })).toBeVisible();
  expect(choosers).toBe(0);
});
