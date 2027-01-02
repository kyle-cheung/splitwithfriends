import type { Locator, Page, Request } from '@playwright/test';
import { bar, composer, expect, expectBackLeaves, historyDepth, openApp, openComposer, settled, sheet, test } from './fixtures';

/** Overlay history wiring, focus/shortcut isolation, and background sync pausing. */

const openDrawer = (page: Page) => page.getByLabel('Open groups menu').click();
const drawer = (page: Page) => page.locator('.sidebar.mobile-open');

test.beforeEach(async ({ page, group }) => {
  expect(group.members).toHaveLength(3);
  await openApp(page);
});

const simple: Record<string, { open: (page: Page) => Promise<void>; overlay: (page: Page) => Locator }> = {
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

test('Back and Escape close drawer, palette, shortcuts, and emoji picker cleanly', async ({ page }) => {
  for (const [name, { open, overlay }] of Object.entries(simple)) {
    await open(page);
    await expect(overlay(page), `${name} open`).toBeVisible();
    await page.goBack();
    await expect(overlay(page), `${name} Back`).toBeHidden();
    await historyDepth(page, 0);

    await open(page);
    await expect(overlay(page), `${name} reopen`).toBeVisible();
    await page.waitForTimeout(100);
    await page.keyboard.press('Escape');
    await expect(overlay(page), `${name} Escape`).toBeHidden();
    await historyDepth(page, 0);
  }
  await expectBackLeaves(page, '/privacy');
});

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

test('Back closes a receipt photo, not the scan screen behind it', async ({ page }) => {
  const photo = await page.screenshot();
  const viewer = sheet(page, 'Receipt photo');
  await openDrawer(page);
  await drawer(page).getByRole('button', { name: 'Scan receipt' }).click();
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
