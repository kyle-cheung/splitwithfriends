import { readFileSync } from 'node:fs';
import type { Page } from '@playwright/test';
import { expect, openApp, test } from './fixtures';

/**
 * Desktop phone-camera handoff (QR code + shareable link mailbox) and Rescan workflow.
 */
test.use({ viewport: { width: 1280, height: 800 }, hasTouch: false, isMobile: false });

const modal = (page: Page) => page.getByRole('dialog', { name: 'Add items' });
const samplePhoto = readFileSync(new URL('../public/icons/icon-192.png', import.meta.url));

test('desktop Take photo opens QR handoff, phone uploads without login, desktop fetches, deletes mailbox, and scans into review', async ({
  page,
  browser,
  group,
}) => {
  expect(group.id).toBeTruthy();
  await openApp(page);

  await page.getByRole('button', { name: /Scan receipt/i }).first().click();
  const dlg = modal(page);
  await expect(dlg).toBeVisible();

  await expect(dlg.getByRole('button', { name: 'Choose photo' })).toBeVisible();
  await expect(dlg.getByRole('button', { name: 'Take photo' })).toBeVisible();

  const createdHandoff = page.waitForResponse(
    (res) => res.url().includes('/api/v1/receipt-handoffs') && res.request().method() === 'POST',
  );
  await dlg.getByRole('button', { name: 'Take photo' }).click();
  expect((await createdHandoff).status()).toBe(201);

  await expect(dlg.getByText('Take a photo with your phone')).toBeVisible();
  await expect(dlg.getByRole('img', { name: /Scan with your phone camera/i })).toBeVisible();
  await expect(dlg.getByText(/Waiting for phone/i)).toBeVisible();
  await expect(dlg.getByRole('button', { name: /Copy link/i })).toBeVisible();
  await expect(dlg.getByRole('button', { name: /Use computer camera instead/i })).toBeVisible();

  const linkText =
    (await dlg.getByRole('textbox', { name: 'Phone camera handoff link' }).inputValue()).trim();
  expect(linkText).toMatch(/\/scan\/[A-Za-z0-9_-]{20,}$/);

  const phoneCtx = await browser.newContext({
    viewport: { width: 390, height: 844 },
    hasTouch: true,
    isMobile: true,
    extraHTTPHeaders: { 'X-Forwarded-For': '9.12.34.56' },
  });
  try {
    const phonePage = await phoneCtx.newPage();
    await phonePage.goto(linkText);

    await expect(
      phonePage.getByRole('heading', { name: 'Take a photo of your receipt' }),
    ).toBeVisible();
    await expect(phonePage.getByText('Connected to your computer')).toBeVisible();

    // Desktop poll sees phone connected
    await expect(dlg.getByText(/Phone connected/i)).toBeVisible({ timeout: 5000 });

    // Phone uploads -> desktop downloads image, deletes mailbox, and scans via /api/v1/receipts/scan
    const mailboxDeleted = page.waitForResponse(
      (res) => res.url().includes('/api/v1/receipt-handoffs/') && res.request().method() === 'DELETE',
    );
    const scanDone = page.waitForResponse(
      (res) => res.url().endsWith('/api/v1/receipts/scan') && res.request().method() === 'POST',
    );
    const choosing = phonePage.waitForEvent('filechooser');
    await phonePage.getByRole('button', { name: 'Choose from library' }).click();
    await (await choosing).setFiles({
      name: 'receipt.png',
      mimeType: 'image/png',
      buffer: samplePhoto,
    });

    await expect(phonePage.getByRole('heading', { name: 'Sent to your computer' })).toBeVisible({
      timeout: 5000,
    });

    expect((await mailboxDeleted).status()).toBe(204);
    expect((await scanDone).ok()).toBe(true);
    await expect(dlg.getByRole('button', { name: 'Zoom' })).toBeVisible({ timeout: 5000 });
    await expect(dlg.getByRole('button', { name: 'Rescan' })).toBeVisible();
    await expect(dlg.getByRole('button', { name: 'Save expense' })).toBeVisible();

    // Mailbox is wiped immediately after desktop fetch, so reloading the link shows a dead link
    const linkStatus = phonePage.waitForResponse((r) => r.url().includes('/api/v1/scan-handoff/'));
    await phonePage.reload();
    expect((await linkStatus).status()).toBe(404);
    await expect(phonePage.getByRole('status')).toHaveCount(0);
    await expect(phonePage.getByRole('button', { name: /Take photo|Choose from library|Try again/ })).toHaveCount(0);
  } finally {
    await phoneCtx.close();
  }
});

test('desktop Rescan returns to the Scan photo screen with Back to review instead of opening Finder', async ({
  page,
  group,
}) => {
  expect(group.id).toBeTruthy();
  await openApp(page);

  await page.getByRole('button', { name: /Scan receipt/i }).first().click();
  const dlg = modal(page);

  // Upload an initial photo from desktop
  const firstPick = page.waitForEvent('filechooser');
  await dlg.getByRole('button', { name: 'Choose photo' }).click();
  const firstScan = page.waitForResponse('**/api/v1/receipts/scan');
  await (await firstPick).setFiles({
    name: 'receipt.png',
    mimeType: 'image/png',
    buffer: samplePhoto,
  });
  expect((await firstScan).ok()).toBe(true);
  await expect(dlg.getByRole('button', { name: 'Rescan' })).toBeVisible();

  // Edit the title to verify Back to review preserves draft edits
  const titleInput = dlg.getByLabel('Expense title');
  await titleInput.fill('Edited Dinner Title');

  // Clicking Rescan must NOT open a file chooser; it returns to the Scan photo screen
  let fileChooserCount = 0;
  page.on('filechooser', () => {
    fileChooserCount += 1;
  });

  await dlg.getByRole('button', { name: 'Rescan' }).click();
  await expect(dlg.getByText('Drop a receipt')).toBeVisible();
  await expect(dlg.getByRole('button', { name: 'Choose photo' })).toBeVisible();
  await expect(dlg.getByRole('button', { name: 'Take photo' })).toBeVisible();
  await expect(dlg.getByRole('button', { name: 'Back to review' })).toBeVisible();
  await page.waitForTimeout(200);
  expect(fileChooserCount).toBe(0);

  // Can open phone QR handoff from the rescan screen, then return to review with edits intact
  await dlg.getByRole('button', { name: 'Take photo' }).click();
  await expect(dlg.getByText('Take a photo with your phone')).toBeVisible();
  await dlg.getByRole('button', { name: 'Back to review' }).click();
  await expect(dlg.getByRole('button', { name: 'Save expense' })).toBeVisible();
  await expect(titleInput).toHaveValue('Edited Dinner Title');
  expect(fileChooserCount).toBe(0);

  // Only clicking "Choose photo" opens the OS file chooser
  await dlg.getByRole('button', { name: 'Rescan' }).click();
  const replacementPick = page.waitForEvent('filechooser');
  await dlg.getByRole('button', { name: 'Choose photo' }).click();
  await replacementPick;
  expect(fileChooserCount).toBe(1);
});

test('Retry scan after a failed replacement retries the failed photo instead of the old receipt', async ({
  page,
  group,
}) => {
  expect(group.id).toBeTruthy();
  await openApp(page);

  await page.getByRole('button', { name: /Scan receipt/i }).first().click();
  const dlg = modal(page);

  // First scan succeeds
  const firstPick = page.waitForEvent('filechooser');
  await dlg.getByRole('button', { name: 'Choose photo' }).click();
  const firstScan = page.waitForResponse('**/api/v1/receipts/scan');
  await (await firstPick).setFiles({
    name: 'receipt-a.png',
    mimeType: 'image/png',
    buffer: samplePhoto,
  });
  expect((await firstScan).ok()).toBe(true);

  // Fail the next /api/v1/receipts/scan call once, then succeed and verify the retried upload filename
  let scanCalls = 0;
  let retriedBodyContainsB = false;
  await page.route('**/api/v1/receipts/scan', async (route) => {
    scanCalls += 1;
    if (scanCalls === 1) {
      await route.fulfill({
        status: 502,
        contentType: 'application/json',
        body: JSON.stringify({ error: { code: 'RECEIPT_SCAN_FAILED', message: 'Temporary provider error' } }),
      });
      return;
    }
    const postData = route.request().postDataBuffer()?.toString('latin1') ?? '';
    retriedBodyContainsB = postData.includes('receipt-b');
    await route.continue();
  });

  await dlg.getByRole('button', { name: 'Rescan' }).click();
  const secondPick = page.waitForEvent('filechooser');
  await dlg.getByRole('button', { name: 'Choose photo' }).click();
  await (await secondPick).setFiles({
    name: 'receipt-b.png',
    mimeType: 'image/png',
    buffer: samplePhoto,
  });

  await expect(dlg.getByText('Temporary provider error')).toBeVisible();
  await expect(dlg.getByRole('button', { name: 'Retry scan' })).toBeVisible();

  // Clicking Retry scan re-submits receipt-b and returns to review
  await dlg.getByRole('button', { name: 'Retry scan' }).click();
  await expect(dlg.getByRole('button', { name: 'Save expense' })).toBeVisible({ timeout: 5000 });
  expect(scanCalls).toBe(2);
  expect(retriedBodyContainsB).toBe(true);
});
