import type { Page } from '@playwright/test';
import { bar, expect, openApp, test } from './fixtures';

/** The camera button: options first, straight to the camera once a photo has been sent. The server's scan is a mock. */

const camera = (page: Page) => bar(page).getByRole('button', { name: 'Scan receipt' });
const scan = (page: Page) => page.getByRole('dialog', { name: 'Add items' });
const library = (page: Page) => scan(page).getByRole('button', { name: 'Choose from library' });

test.beforeEach(async ({ page, group }) => {
  expect(group.id).toBeTruthy();
  await openApp(page);
});

test('the first tap shows the options and the AI note, not the camera', async ({ page }) => {
  let choosers = 0;
  page.on('filechooser', () => (choosers += 1));
  await camera(page).click();
  await expect(scan(page).getByRole('button', { name: 'Take photo' })).toBeVisible();
  await expect(library(page)).toBeVisible();
  await expect(scan(page).getByRole('button', { name: 'Enter by hand' })).toBeVisible();
  await expect(scan(page).locator('a[href*="/privacy"]')).toBeVisible();
  await expect(scan(page).getByText(/drop/i)).toHaveCount(0);
  await page.waitForTimeout(500);
  expect(choosers).toBe(0);
});

test('after a photo has been sent, the next tap opens the camera over the options', async ({ page }) => {
  const photo = await page.screenshot();
  await camera(page).click();
  const picking = page.waitForEvent('filechooser');
  await library(page).click();
  const scanned = page.waitForResponse('**/api/v1/receipts/scan');
  await (await picking).setFiles({ name: 'receipt.png', mimeType: 'image/png', buffer: photo });
  expect((await scanned).ok()).toBe(true);
  await expect(scan(page).getByRole('button', { name: 'Zoom' })).toBeVisible();

  await openApp(page);
  const launching = page.waitForEvent('filechooser');
  await camera(page).click();
  const launched = await launching;
  expect(await launched.element().getAttribute('capture')).toBe('environment');
  // Nothing chosen, as when the camera is cancelled.
  await expect(library(page)).toBeVisible();
});

test('mobile Rescan opens options instead of jumping straight to the library', async ({ page }) => {
  const photo = await page.screenshot();
  await camera(page).click();
  const picking = page.waitForEvent('filechooser');
  await library(page).click();
  const scanned = page.waitForResponse('**/api/v1/receipts/scan');
  await (await picking).setFiles({ name: 'receipt.png', mimeType: 'image/png', buffer: photo });
  expect((await scanned).ok()).toBe(true);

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
