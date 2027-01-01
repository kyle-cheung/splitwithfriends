import type { Page, Request, Response } from '@playwright/test';
import { expect, settled, test, type Api, type SeededGroup } from './fixtures';

/** The group screen loads from one consistent snapshot (ticket g1sp), on phone and desktop. */

const headerTitle = (page: Page) => page.locator('h1.gh-title');
const visibleText = (page: Page, text: string) => page.getByText(text).locator('visible=true').first();

const SNAPSHOT = /^\/api\/v1\/groups\/[^/]+\/snapshot$/;
// What the group screen fetched before the snapshot: the group, its members, expenses, balances and payments.
const LEGACY = /^\/api\/v1\/groups\/[^/]+(\/members|\/expenses|\/balances|\/settlements)?$/;

const snapshotPath = (group: SeededGroup) => `/api/v1/groups/${group.id}/snapshot`;
const isSnapshotOf = (group: SeededGroup) => (r: Request | Response) =>
  new URL(r.url()).pathname === snapshotPath(group);

interface GroupLoads {
  snapshots: string[];
  legacy: string[];
}

/** Records every group-screen read the page makes, from before it opens. */
function watchGroupLoads(page: Page): GroupLoads {
  const loads: GroupLoads = { snapshots: [], legacy: [] };
  page.on('request', (request: Request) => {
    if (request.method() !== 'GET') return;
    const path = new URL(request.url()).pathname;
    if (SNAPSHOT.test(path)) loads.snapshots.push(path);
    else if (LEGACY.test(path)) loads.legacy.push(path);
  });
  return loads;
}

/** Snapshot requests made since the last call. */
function takeSnapshots(loads: GroupLoads): string[] {
  return loads.snapshots.splice(0);
}

/** Resolves once the page has had the chance to act on everything that has already arrived. */
async function letPageSettle(page: Page): Promise<void> {
  await page.evaluate(
    () => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(() => setTimeout(resolve, 100)))),
  );
}

async function seedTwoGroups(api: Api): Promise<{ alpha: SeededGroup; beta: SeededGroup }> {
  await api.register();
  const alpha = await api.createGroup('Alpha house');
  await api.addExpense(alpha, 'Alpha dinner', 3000);
  const beta = await api.createGroup('Beta trip');
  await api.addExpense(beta, 'Beta lunch', 1800);
  return { alpha, beta };
}

const expenseOf = (group: SeededGroup) => (group.name === 'Alpha house' ? 'Alpha dinner' : 'Beta lunch');

/** Opens the app and reports which group it opened on, and which one it didn't. */
async function openHome(
  page: Page,
  groups: { alpha: SeededGroup; beta: SeededGroup },
): Promise<{ opened: SeededGroup; other: SeededGroup }> {
  await page.goto('/');
  const title = headerTitle(page);
  await expect(title).toHaveText(/Alpha house|Beta trip/);
  const opened = (await title.innerText()).trim() === groups.alpha.name ? groups.alpha : groups.beta;
  const other = opened === groups.alpha ? groups.beta : groups.alpha;
  await expect(visibleText(page, expenseOf(opened))).toBeVisible();
  return { opened, other };
}

async function pickGroup(page: Page, isPhone: boolean, group: SeededGroup): Promise<void> {
  if (isPhone) {
    const drawer = page.locator('.sidebar.mobile-open');
    if (!(await drawer.isVisible())) {
      await page.getByLabel('Open groups menu').click();
      await expect(drawer).toBeVisible();
    }
    await settled(drawer);
  }
  await page.locator('.sidebar .group-row', { hasText: group.name }).click();
}

/** Fires the window focus that starts a background sync. Syncs are throttled to one per 5s. */
async function refocusAfterThrottle(page: Page): Promise<void> {
  await page.waitForTimeout(5200);
  await page.evaluate(() => window.dispatchEvent(new Event('focus')));
}

/** Holds the first snapshot of a group after the server has answered it, until released. */
async function holdFirstSnapshot(page: Page, group: SeededGroup): Promise<{ read: Promise<void>; release: () => void }> {
  let release!: () => void;
  const held = new Promise<void>((resolve) => (release = resolve));
  let markRead!: () => void;
  const read = new Promise<void>((resolve) => (markRead = resolve));
  let intercepted = false;
  await page.route(`**${snapshotPath(group)}`, async (route) => {
    if (intercepted) {
      await route.continue();
      return;
    }
    intercepted = true;
    // Read now, deliver later: the body describes the database as it was before anything that follows.
    const response = await route.fetch();
    markRead();
    await held;
    await route.fulfill({ response });
  });
  return { read, release };
}

/** Releases a held snapshot and waits until its whole body has reached the page and the page has handled it. */
async function deliverHeld(page: Page, group: SeededGroup, release: () => void): Promise<void> {
  const delivered = page.waitForResponse(isSnapshotOf(group));
  release();
  await (await delivered).finished();
  await letPageSettle(page);
}

for (const mode of ['phone', 'desktop'] as const) {
  const isPhone = mode === 'phone';

  test.describe(`${mode}`, () => {
    if (!isPhone) {
      test.use({ viewport: { width: 1280, height: 800 }, isMobile: false, hasTouch: false });
    }

    test('opening, switching and refreshing a group each read exactly one snapshot and nothing else', async ({
      page,
      api,
    }) => {
      const groups = await seedTwoGroups(api);
      const loads = watchGroupLoads(page);

      const { opened, other } = await openHome(page, groups);
      await letPageSettle(page);
      expect(takeSnapshots(loads), 'opening').toEqual([snapshotPath(opened)]);

      await pickGroup(page, isPhone, other);
      await expect(headerTitle(page)).toHaveText(other.name);
      await expect(visibleText(page, expenseOf(other))).toBeVisible();
      await letPageSettle(page);
      expect(takeSnapshots(loads), 'switching').toEqual([snapshotPath(other)]);

      // A background sync on refocus re-reads the open group the same way.
      const synced = page.waitForResponse(isSnapshotOf(other));
      await refocusAfterThrottle(page);
      await (await synced).finished();
      await letPageSettle(page);
      expect(takeSnapshots(loads), 'refreshing').toEqual([snapshotPath(other)]);

      expect(loads.legacy, 'group screen must not fall back to the per-resource endpoints').toEqual([]);
    });

    test('a slow snapshot for a group left mid-load never replaces the group picked after it', async ({
      page,
      api,
    }) => {
      const groups = await seedTwoGroups(api);
      const { opened, other } = await openHome(page, groups);

      const { read, release } = await holdFirstSnapshot(page, other);
      await pickGroup(page, isPhone, other);
      await read;
      await expect(headerTitle(page)).toHaveText(other.name);

      // Go back before that snapshot lands; this group's own load finishes first.
      await pickGroup(page, isPhone, opened);
      await expect(headerTitle(page)).toHaveText(opened.name);
      await expect(visibleText(page, expenseOf(opened))).toBeVisible();

      // Now let the stale snapshot land in full. It must be dropped, not painted over the open group.
      await deliverHeld(page, other, release);

      await expect(headerTitle(page)).toHaveText(opened.name);
      await expect(visibleText(page, expenseOf(opened))).toBeVisible();
      await expect(page.getByText(expenseOf(other)).locator('visible=true')).toHaveCount(0);
      await expect(page.locator('.toast-msg')).toHaveCount(0);
    });

    test('an older refresh of the same group that lands last never undoes a newer one', async ({ page, api }) => {
      const groups = await seedTwoGroups(api);
      const { opened } = await openHome(page, groups);

      // Refresh #1, a background sync, reads the group and is held before it reaches the page.
      const { read, release } = await holdFirstSnapshot(page, opened);
      await refocusAfterThrottle(page);
      await read;

      // Someone else adds an expense, then refresh #2 (saving a group setting) reads it and lands first.
      await api.addExpense(opened, 'Late taxi', 4200);
      const newer = page.waitForResponse(isSnapshotOf(opened));
      await page.getByLabel(/^Group settings/).click();
      await page.getByRole('dialog', { name: 'Group settings' }).getByRole('radio', { name: 'Exact' }).click();
      await (await newer).finished();
      await page.keyboard.press('Escape');
      await expect(page.getByRole('dialog', { name: 'Group settings' })).toBeHidden();
      await expect(visibleText(page, 'Late taxi')).toBeVisible();

      // Refresh #1 now lands in full with the older expense list. Same group, so only refreshSeq can reject it.
      await deliverHeld(page, opened, release);

      await expect(headerTitle(page)).toHaveText(opened.name);
      await expect(visibleText(page, 'Late taxi')).toBeVisible();
      await expect(visibleText(page, expenseOf(opened))).toBeVisible();
    });
  });
}
