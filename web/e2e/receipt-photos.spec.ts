import { readFileSync } from 'node:fs';
import type { Locator, Page } from '@playwright/test';
import { composer, expect, openApp, openComposer, test } from './fixtures';

/**
 * Non-itemized receipt photos:
 * - Composer-first raw upload ($0, zero AI until Items)
 * - Inspector header slot view / remove + Undo
 * - Desktop drag-and-drop onto empty table space and onto individual expense rows
 */
test.use({ viewport: { width: 1280, height: 800 }, hasTouch: false, isMobile: false });

const samplePhoto = readFileSync(new URL('../public/icons/icon-192.png', import.meta.url));
const row = (page: Page, title: string) =>
  page.locator('.et-desktop [role="row"]').filter({ hasText: title });

async function dropImageOn(target: Locator, fileName = 'receipt.png'): Promise<void> {
  const bytes = Array.from(samplePhoto);
  await target.evaluate(
    (el, { data, name }) => {
      const file = new File([new Uint8Array(data)], name, { type: 'image/png' });
      const dt = new DataTransfer();
      dt.items.add(file);
      el.dispatchEvent(new DragEvent('dragenter', { bubbles: true, cancelable: true, dataTransfer: dt }));
      el.dispatchEvent(new DragEvent('dragover', { bubbles: true, cancelable: true, dataTransfer: dt }));
      el.dispatchEvent(new DragEvent('drop', { bubbles: true, cancelable: true, dataTransfer: dt }));
    },
    { data: bytes, name: fileName },
  );
}

test('dropping onto empty table space stages a photo in QuickAddBar with zero AI, attaches on save, and supports Inspector lightbox remove + Undo', async ({
  page,
  group,
}) => {
  expect(group.id).toBeTruthy();
  let aiCalls = 0;
  page.on('request', (req) => {
    if (req.url().includes('/api/v1/receipts/scan') || /\/api\/v1\/receipts\/[^/]+\/extract$/.test(req.url())) {
      aiCalls += 1;
    }
  });

  await openApp(page);
  await expect(row(page, 'Groceries')).toBeVisible();

  // Pressing P inside Expense title types 'p' normally; pressing P in Amount opens Add receipt
  const titleInput = page.getByLabel('Expense title');
  await titleInput.click();
  await titleInput.press('p');
  await expect(titleInput).toHaveValue('p');
  await expect(page.getByRole('dialog', { name: 'Add receipt' })).toBeHidden();
  await titleInput.fill('');

  const amountInput = page.getByLabel('Expense amount');
  await amountInput.click();
  await amountInput.press('p');
  await expect(page.getByRole('dialog', { name: 'Add receipt' })).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.getByRole('dialog', { name: 'Add receipt' })).toBeHidden();

  // Drop onto empty space below expense rows
  const uploaded = page.waitForResponse(
    (res) => res.url().endsWith('/api/v1/receipts') && res.request().method() === 'POST',
  );
  await dropImageOn(page.locator('.et-wrap'), 'dinner-bill.png');
  expect((await uploaded).status()).toBe(201);
  expect(aiCalls).toBe(0);

  // Thumbnail is staged in QuickAddBar and Title is focused
  await expect(page.getByRole('button', { name: 'View staged receipt' })).toBeVisible();
  await titleInput.fill('Uber to Cantina');
  await amountInput.fill('35');

  // Pressing P in the focused composer (outside the title input) opens the staged receipt lightbox
  await amountInput.press('p');
  await expect(page.getByRole('dialog', { name: 'Receipt photo' })).toBeVisible();
  await page.keyboard.press('Escape');
  await expect(page.getByRole('dialog', { name: 'Receipt photo' })).toBeHidden();

  const created = page.waitForResponse(
    (res) => /\/api\/v1\/groups\/[^/]+\/expenses$/.test(res.url()) && res.request().method() === 'POST',
  );
  await page.getByRole('button', { name: /^Add/ }).click();
  const createRes = await created;
  expect(createRes.status()).toBe(201);
  const createdJson = (await createRes.json()) as { receipt_id?: string };
  expect(createdJson.receipt_id).toBeTruthy();
  expect(aiCalls).toBe(0);

  // Open Inspector -> header slot shows attached receipt thumbnail
  const uberRow = row(page, 'Uber to Cantina');
  await uberRow.hover();
  await uberRow.getByRole('button', { name: 'Open details for Uber to Cantina' }).click();
  const inspectorSlot = page.getByRole('button', { name: 'View receipt for Uber to Cantina' });
  await expect(inspectorSlot).toBeVisible();
  await inspectorSlot.click();

  const lightbox = page.getByRole('dialog', { name: 'Receipt photo' });
  await expect(lightbox).toBeVisible();

  // Remove receipt -> immediate detach + Undo toast restores it
  const removed = page.waitForResponse(
    (res) =>
      /\/api\/v1\/expenses\/[^/]+\/receipt(?:\?.*)?$/.test(res.url()) &&
      res.request().method() === 'DELETE',
  );
  await lightbox.getByRole('button', { name: 'Remove' }).click();
  expect((await removed).status()).toBe(200);
  await expect(lightbox).toBeHidden();
  await expect(page.getByRole('button', { name: 'Add receipt to Uber to Cantina' })).toBeVisible();

  const restored = page.waitForResponse(
    (res) => /\/api\/v1\/expenses\/[^/]+\/receipt$/.test(res.url()) && res.request().method() === 'PUT',
  );
  await page.getByRole('button', { name: 'Undo' }).click();
  expect((await restored).status()).toBe(200);
  await expect(page.getByRole('button', { name: 'View receipt for Uber to Cantina' })).toBeVisible();
});

test('dropping onto a row without a receipt attaches immediately; dropping onto a row with a receipt prompts to replace', async ({
  page,
  group,
}) => {
  expect(group.id).toBeTruthy();
  await openApp(page);

  const groceriesRow = row(page, 'Groceries');
  await expect(groceriesRow).toBeVisible();

  // First drop onto a row without a receipt attaches immediately
  const firstAttach = page.waitForResponse(
    (res) => /\/api\/v1\/expenses\/[^/]+\/receipt$/.test(res.url()) && res.request().method() === 'PUT',
  );
  await dropImageOn(groceriesRow, 'first-receipt.png');
  const firstRes = await firstAttach;
  expect(firstRes.status()).toBe(200);
  const firstBody = (await firstRes.json()) as { receipt_id?: string };
  expect(firstBody.receipt_id).toBeTruthy();

  // Second drop onto the same row opens Replace receipt? confirmation modal
  await dropImageOn(groceriesRow, 'second-receipt.png');
  const confirmModal = page.getByRole('dialog', { name: 'Replace receipt?' });
  await expect(confirmModal).toBeVisible();

  // Cancel keeps existing receipt
  await confirmModal.getByRole('button', { name: 'Cancel' }).click();
  await expect(confirmModal).toBeHidden();

  // Drop again and confirm Replace
  await dropImageOn(groceriesRow, 'second-receipt.png');
  await expect(confirmModal).toBeVisible();
  const replaced = page.waitForResponse(
    (res) => /\/api\/v1\/expenses\/[^/]+\/receipt$/.test(res.url()) && res.request().method() === 'PUT',
  );
  await confirmModal.getByRole('button', { name: 'Replace', exact: true }).click();
  const replacedRes = await replaced;
  expect(replacedRes.status()).toBe(200);
  const replacedBody = (await replacedRes.json()) as { receipt_id?: string };
  expect(replacedBody.receipt_id).toBeTruthy();
  expect(replacedBody.receipt_id).not.toBe(firstBody.receipt_id);
  await expect(confirmModal).toBeHidden();
});

test('AI extraction triggers only when entering Items after staging a receipt in QuickAddBar', async ({
  page,
  group,
}) => {
  expect(group.id).toBeTruthy();
  let extractCalls = 0;
  page.on('request', (req) => {
    if (/\/api\/v1\/receipts\/[^/]+\/extract$/.test(req.url())) {
      extractCalls += 1;
    }
  });

  await openApp(page);
  await expect(row(page, 'Groceries')).toBeVisible();

  // Stage receipt via empty-space drop (zero AI calls)
  const uploaded = page.waitForResponse(
    (res) => res.url().endsWith('/api/v1/receipts') && res.request().method() === 'POST',
  );
  await dropImageOn(page.locator('.et-wrap'), 'izakaya.png');
  expect((await uploaded).status()).toBe(201);
  expect(extractCalls).toBe(0);

  // Open Split popover -> click Itemized -> AI extraction fires on demand
  await page.locator('.qa-bar').getByRole('button', { name: /Split/i }).click();
  const extracted = page.waitForResponse(
    (res) => /\/api\/v1\/receipts\/[^/]+\/extract$/.test(res.url()) && res.request().method() === 'POST',
  );
  await page.locator('.sp-popover').getByRole('tab', { name: /Itemized/i }).click();
  expect((await extracted).status()).toBe(200);
  expect(extractCalls).toBe(1);

  const scanDialog = page.getByRole('dialog', { name: 'Add items' });
  await expect(scanDialog).toBeVisible();
  await expect(scanDialog.getByRole('button', { name: 'Save expense' })).toBeVisible();
});

test.describe('mobile phone composer', () => {
  test.use({ viewport: { width: 393, height: 852 }, hasTouch: true, isMobile: true });

  test('typing "p" in the mobile composer description does not trigger the desktop P hotkey', async ({
    page,
    group,
  }) => {
    expect(group.id).toBeTruthy();
    await openApp(page);
    await openComposer(page);
    const sheet = composer(page);
    await expect(sheet).toBeVisible();

    const descInput = sheet.getByLabel('Description');
    await descInput.click();
    await descInput.pressSequentially('pizza shop');
    await expect(descInput).toHaveValue('pizza shop');
    await expect(page.getByRole('dialog', { name: 'Add receipt' })).toBeHidden();
  });
});
