import type { Locator, Page, Request } from '@playwright/test';
import { bar, composer, drag, expect, expectBackLeaves, openApp, openComposer, settled, sheet, test } from './fixtures';

/** What Back does to each overlay in the real app, and adding an expense through the composer. */

const openDrawer = (page: Page) => page.getByLabel('Open groups menu').click();
const drawer = (page: Page) => page.locator('.sidebar.mobile-open');

test.beforeEach(async ({ page, group }) => {
  expect(group.members).toHaveLength(3);
  await openApp(page);
});

test('adds an expense', async ({ page }) => {
  await openComposer(page);
  await expect(page.getByLabel('Description')).toBeFocused();
  await page.keyboard.type('Dinner');
  await page.keyboard.press('Enter');
  await page.keyboard.type('84.50');
  await composer(page).getByRole('button', { name: 'Add expense' }).click();
  await expect(composer(page)).toBeHidden();
  await expect(page.locator('.et-mobile').getByText('Dinner')).toBeVisible();
  await page.waitForTimeout(200);
  await expectBackLeaves(page, '/privacy');
});

test('the composer keeps its draft when Back closes it', async ({ page }) => {
  await openComposer(page);
  await page.getByLabel('Description').fill('Dinner');
  await page.goBack();
  await expect(composer(page)).toBeHidden();
  await openComposer(page);
  await expect(page.getByLabel('Description')).toHaveValue('Dinner');
  await drag(page, composer(page).locator('[data-sheet-handle]'), 300);
  await expect(composer(page)).toBeHidden();
  await page.waitForTimeout(200);
  await expectBackLeaves(page, '/privacy');
});

test("the composer can't be closed while it saves", async ({ page }) => {
  let respond = () => {};
  const held = new Promise<void>((resolve) => (respond = resolve));
  await page.route('**/api/v1/groups/*/expenses', async (route) => {
    if (route.request().method() === 'POST') await held;
    await route.continue();
  });
  await openComposer(page);
  await page.getByLabel('Description').fill('Dinner');
  await composer(page).getByLabel('Amount', { exact: true }).fill('10');
  await composer(page).getByRole('button', { name: 'Add expense' }).click();
  await expect(composer(page).getByRole('button', { name: 'Adding...' })).toBeVisible();
  await page.goBack();
  await page.keyboard.press('Escape');
  await page.waitForTimeout(300);
  await expect(composer(page)).toBeVisible();
  respond();
  await expect(composer(page)).toBeHidden();
  await page.waitForTimeout(200);
  await expectBackLeaves(page, '/privacy');
});

const simple: Record<string, { open: (page: Page) => Promise<void>; overlay: (page: Page) => Locator }> = {
  composer: { open: openComposer, overlay: composer },
  'groups drawer': { open: openDrawer, overlay: drawer },
  'command palette': {
    open: async (page) => {
      await openDrawer(page);
      await page.getByRole('button', { name: 'Open command palette' }).click();
    },
    overlay: (page) => sheet(page, 'Command palette'),
  },
  'shortcuts list': {
    open: (page) => page.keyboard.press('?'),
    overlay: (page) => sheet(page, 'Keyboard shortcuts'),
  },
  'emoji picker': {
    open: (page) => page.locator('.gh-emoji-btn').click(),
    overlay: (page) => sheet(page, 'Choose group emoji'),
  },
};

for (const [name, { open, overlay }] of Object.entries(simple)) {
  test(`Back closes the ${name}, then leaves`, async ({ page }) => {
    await open(page);
    await expect(overlay(page)).toBeVisible();
    await page.goBack();
    await expect(overlay(page)).toBeHidden();
    await expect(page).toHaveURL(/\/$/);
    await expectBackLeaves(page, '/privacy');
  });

  test(`Escape closes the ${name} and leaves no extra entry`, async ({ page }) => {
    await open(page);
    await expect(overlay(page)).toBeVisible();
    await page.waitForTimeout(100);
    await page.keyboard.press('Escape');
    await expect(overlay(page)).toBeHidden();
    await page.waitForTimeout(200);
    await expectBackLeaves(page, '/privacy');
  });
}

test('drawer to palette to composer uses one entry throughout', async ({ page }) => {
  await openDrawer(page);
  await settled(drawer(page));
  const length = await page.evaluate(() => history.length);
  await page.getByRole('button', { name: 'Open command palette' }).click();
  await expect(sheet(page, 'Command palette')).toBeVisible();
  await expect(drawer(page)).toBeHidden();
  await page.getByRole('option', { name: 'New expense' }).click();
  await expect(composer(page)).toBeVisible();
  await page.waitForTimeout(200);
  expect(await page.evaluate(() => history.length)).toBe(length);
  await page.goBack();
  await expect(composer(page)).toBeHidden();
  await expectBackLeaves(page, '/privacy');
});

test('Back closes only the emoji picker, not the dialog under it', async ({ page }) => {
  await openDrawer(page);
  await page.getByRole('button', { name: /new group|create group/i }).first().click();
  const dialog = sheet(page, 'Create group');
  await dialog.getByRole('button', { name: 'Choose group emoji' }).click();
  await expect(sheet(page, 'Choose group emoji')).toBeVisible();
  await page.goBack();
  await expect(sheet(page, 'Choose group emoji')).toBeHidden();
  await expect(dialog).toBeVisible();
});

test('Back closes a receipt photo, not what it was opened from', async ({ page }) => {
  const photo = await page.screenshot();
  const viewer = sheet(page, 'Receipt photo');
  await bar(page).getByRole('button', { name: 'Scan receipt' }).click();
  const scan = page.getByRole('dialog', { name: 'Add items' });
  await scan.locator('input[type="file"]').first().setInputFiles({
    name: 'receipt.png',
    mimeType: 'image/png',
    buffer: photo,
  });
  await scan.getByRole('button', { name: 'Zoom' }).click();
  await expect(viewer).toBeVisible();
  await page.goBack();
  await expect(viewer).toBeHidden();
  await expect(scan).toBeVisible();

  await scan.getByRole('button', { name: 'Save expense' }).click();
  await expect(scan).toBeHidden();
  await sheet(page, 'Expense details').getByRole('button', { name: 'Receipt', exact: true }).click();
  await expect(viewer).toBeVisible();
  await page.goBack();
  await expect(viewer).toBeHidden();
  await expect(sheet(page, 'Expense details')).toBeVisible();
});

test('background sync waits while the composer is open', async ({ page, group }) => {
  const isGroupSync = (req: Request) =>
    req.method() === 'GET' && new URL(req.url()).pathname === `/api/v1/groups/${group.id}/snapshot`;
  let syncs = 0;
  page.on('request', (req) => {
    if (isGroupSync(req)) syncs += 1;
  });
  const refocus = () => page.evaluate(() => window.dispatchEvent(new Event('focus')));
  await page.waitForTimeout(5200); // Sync is throttled to once every 5s.
  await openComposer(page);
  await refocus();
  // Nothing to wait for when no request should go out; give a would-be sync time to start.
  await page.waitForTimeout(300);
  expect(syncs).toBe(0);
  await page.goBack();
  await expect(composer(page)).toBeHidden();
  const synced = page.waitForRequest(isGroupSync);
  await refocus();
  await synced;
  expect(syncs).toBe(1);
});

test('reloading with the composer open shows the list', async ({ page }) => {
  await openComposer(page);
  await expect(composer(page)).toBeVisible();
  await page.reload();
  await expect(page.locator('.et-mobile').getByText('Airport taxi')).toBeVisible();
  await expect(composer(page)).toBeHidden();
  await page.waitForTimeout(300);
  await expectBackLeaves(page, '/privacy');
});

test('app shortcuts are off while the composer is open and back on after', async ({ page }) => {
  await openComposer(page);
  await composer(page).getByText('New expense').click();
  await page.evaluate(() => (document.activeElement as HTMLElement).blur());
  await page.keyboard.press('g');
  await expect(sheet(page, 'Create group')).toBeHidden();
  await page.keyboard.press('Escape');
  await expect(composer(page)).toBeHidden();
  await page.keyboard.press('g');
  await expect(sheet(page, 'Create group')).toBeVisible();
});

test.describe('desktop', () => {
  test.use({ viewport: { width: 1280, height: 800 }, isMobile: false, hasTouch: false });

  test('overlays stay out of browser history', async ({ page }) => {
    const length = await page.evaluate(() => history.length);
    await page.keyboard.press('?');
    await expect(sheet(page, 'Keyboard shortcuts')).toBeVisible();
    await page.keyboard.press('Escape');
    await expect(sheet(page, 'Keyboard shortcuts')).toBeHidden();
    await page.keyboard.press('/');
    await expect(sheet(page, 'Command palette')).toBeVisible();
    expect(await page.evaluate(() => history.length)).toBe(length);
    await expectBackLeaves(page, '/privacy');
  });
});
