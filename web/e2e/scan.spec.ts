import type { Page } from '@playwright/test';
import { bar, composer, expect, expectBackLeaves, historyDepth, openApp, openComposer, test } from './fixtures';

/** A receipt photo from a phone camera button is staged at once ($0, no AI), then offered for splitting by item. */

const capture = (page: Page) => page.getByRole('dialog', { name: 'Add receipt' });
const choice = (page: Page) => page.getByRole('dialog', { name: 'Receipt added' });
const items = (page: Page) => page.getByRole('dialog', { name: 'Add items' });
const staged = (page: Page) => composer(page).getByRole('button', { name: 'View staged receipt' });

let aiCalls = 0;

test.beforeEach(async ({ page, group }) => {
  expect(group.id).toBeTruthy();
  aiCalls = 0;
  page.on('request', (req) => {
    if (req.url().endsWith('/api/v1/receipts/scan') || /\/api\/v1\/receipts\/[^/]+\/extract$/.test(req.url())) {
      aiCalls += 1;
    }
  });
  await openApp(page);
});

/** Choose a photo in the open capture sheet and wait for the raw upload. */
async function uploadPhoto(page: Page): Promise<void> {
  const photo = await page.screenshot();
  const picking = page.waitForEvent('filechooser');
  await capture(page).getByRole('button', { name: 'Choose from library' }).click();
  const uploaded = page.waitForResponse(
    (res) => res.url().endsWith('/api/v1/receipts') && res.request().method() === 'POST',
  );
  await (await picking).setFiles({ name: 'receipt.png', mimeType: 'image/png', buffer: photo });
  expect((await uploaded).status()).toBe(201);
  await expect(choice(page)).toBeVisible();
}

test('Split by item reads the receipt with AI only after the tap, once', async ({ page }) => {
  await bar(page).getByRole('button', { name: 'Add receipt' }).click();
  await uploadPhoto(page);
  expect(aiCalls).toBe(0);

  const extracted = page.waitForResponse(
    (res) => /\/api\/v1\/receipts\/[^/]+\/extract$/.test(res.url()) && res.request().method() === 'POST',
  );
  await choice(page).getByRole('button', { name: 'Split by item' }).click();
  expect((await extracted).ok()).toBe(true);
  await expect(items(page).getByRole('button', { name: 'Zoom' })).toBeVisible();
  // The group is already chosen, as from the composer's Items
  await expect(items(page).getByLabel('Destination group')).toHaveCount(0);
  expect(aiCalls).toBe(1);
});

test('Just attach photo from the sheet camera keeps the typed draft and the photo', async ({ page }) => {
  await openComposer(page);
  await composer(page).getByLabel('Amount', { exact: true }).fill('42');
  await composer(page).getByRole('button', { name: 'Add receipt' }).click();
  await uploadPhoto(page);

  await choice(page).getByRole('button', { name: 'Just attach photo' }).click();
  await expect(choice(page)).toBeHidden();
  await expect(composer(page).getByLabel('Amount', { exact: true })).toHaveValue('42');
  await expect(staged(page)).toBeVisible();
  // Description is empty, so typing can start at once
  await expect(composer(page).getByLabel('Description')).toBeFocused();
  await historyDepth(page, 1);
  expect(aiCalls).toBe(0);
});

test('Back from the step lands in the sheet with the photo, leaving no extra history', async ({ page }) => {
  await bar(page).getByRole('button', { name: 'Add receipt' }).click();
  await uploadPhoto(page);

  await page.goBack();
  await expect(choice(page)).toBeHidden();
  await expect(staged(page)).toBeVisible();
  await historyDepth(page, 1);

  await page.goBack();
  await expect(composer(page)).toBeHidden();
  await expectBackLeaves(page, '/privacy');
});

test('leaving Split by item with Back returns to the sheet with the draft and photo', async ({ page }) => {
  await openComposer(page);
  await composer(page).getByLabel('Description').fill('Dinner');
  await composer(page).getByRole('button', { name: 'Add receipt' }).click();
  await uploadPhoto(page);
  await choice(page).getByRole('button', { name: 'Split by item' }).click();
  await expect(items(page).getByRole('button', { name: 'Zoom' })).toBeVisible();
  await historyDepth(page, 1);

  await page.goBack();
  // The items read from the photo count as work, so Back asks first
  await page.getByRole('button', { name: 'Discard' }).click();
  await expect(items(page)).toBeHidden();
  await expect(composer(page).getByLabel('Description')).toHaveValue('Dinner');
  await expect(staged(page)).toBeVisible();
});
