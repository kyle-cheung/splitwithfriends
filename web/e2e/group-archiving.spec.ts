import type { Locator, Page } from '@playwright/test';
import { badTargets } from './hitTargets';
import { composer, expect, openComposer, settled, sheet, test, type Api, type SeededGroup } from './fixtures';

/** Personal group archiving (ticket hqnj): desktop + phone flows, keyboard nav, animations, pickers & touch targets. */

const sidebar = (page: Page) => page.locator('.sidebar');
const groupsTab = (page: Page) => sidebar(page).locator('.sb-tab').filter({ hasText: /^Groups/ });
const archivedTab = (page: Page) => sidebar(page).locator('.sb-tab').filter({ hasText: /^Archived/ });
const headerTitle = (page: Page) => page.locator('h1.gh-title');
const archivedChip = (page: Page) => page.locator('.group-header .gh-state-chip', { hasText: 'Archived' });
const groupSettingsDialog = (page: Page) => page.getByRole('dialog', { name: 'Group settings' });

async function openHome(page: Page, expectedTitle?: string): Promise<string> {
  await page.goto('/');
  const title = headerTitle(page);
  await expect(title).toBeVisible();
  if (expectedTitle) {
    await expect(title).toHaveText(expectedTitle);
    return expectedTitle;
  }
  await expect(title).not.toHaveText('No group selected');
  return (await title.innerText()).trim();
}

async function listGroupNamesByStatus(
  api: Api,
): Promise<{ active: string[]; archived: string[] }> {
  const res = await api.call<{ groups: Array<{ name: string; status: string }> }>('GET', '/groups');
  return {
    active: res.groups.filter((g) => g.status !== 'archived').map((g) => g.name),
    archived: res.groups.filter((g) => g.status === 'archived').map((g) => g.name),
  };
}

async function archiveViaApi(api: Api, group: SeededGroup, archived = true): Promise<void> {
  await api.call('PUT', `/groups/${group.id}/archive`, { archived });
}

async function openSidebar(page: Page, isPhone: boolean): Promise<void> {
  if (!isPhone) return;
  const drawer = page.locator('.sidebar.mobile-open');
  if (await drawer.isVisible()) return;
  await page.getByLabel('Open groups menu').click();
  await expect(drawer).toBeVisible();
  await settled(drawer);
}

async function closeSidebar(page: Page, isPhone: boolean): Promise<void> {
  if (!isPhone) return;
  const drawer = page.locator('.sidebar.mobile-open');
  if (!(await drawer.isVisible())) return;
  await page.getByLabel('Close navigation').click();
  await expect(drawer).toBeHidden();
}

async function openGroupSettings(page: Page): Promise<Locator> {
  await page.getByLabel(/^Group settings/).click();
  const dialog = groupSettingsDialog(page);
  await expect(dialog).toBeVisible();
  return dialog;
}

async function dismissToastIfVisible(page: Page): Promise<void> {
  const closeBtn = page.getByRole('button', { name: 'Dismiss notification' }).first();
  if (await closeBtn.isVisible().catch(() => false)) {
    await closeBtn.click();
    await expect(closeBtn).toBeHidden();
  }
}

async function waitForTabAnimations(page: Page): Promise<void> {
  await sidebar(page).evaluate(async (el) => {
    const anims = el
      .getAnimations({ subtree: true })
      .filter((a) => a.effect?.getComputedTiming().endTime !== Infinity);
    await Promise.allSettled(anims.map((a) => a.finished));
    await new Promise((r) => requestAnimationFrame(() => requestAnimationFrame(r)));
  });
}

async function expectUnderlineAligned(page: Page, tab: Locator): Promise<void> {
  await expect
    .poll(async () => {
      const [tabBox, indBox] = await Promise.all([
        tab.boundingBox(),
        sidebar(page).locator('.sb-tab-ind').boundingBox(),
      ]);
      if (!tabBox || !indBox) return Number.POSITIVE_INFINITY;
      return Math.max(Math.abs(tabBox.x - indBox.x), Math.abs(tabBox.width - indBox.width));
    })
    .toBeLessThanOrEqual(1.5);
}

async function assertNoHorizontalOverflow(root: Locator, label: string): Promise<void> {
  const spill = await root.evaluate((el) => {
    const doc = document.documentElement;
    return Math.max(doc.scrollWidth - window.innerWidth, el === document.body ? 0 : el.scrollWidth - el.clientWidth);
  });
  expect(spill, `${label}: horizontal overflow`).toBeLessThanOrEqual(0);
}

async function setupQuietGroupRoutes(
  page: Page,
  quietGroupId: string,
  state: { archived: boolean; listRequests: number },
): Promise<void> {
  const quietTime = '2026-10-01T00:00:00Z';

  await page.route('**/api/v1/groups', async (route) => {
    if (route.request().method() !== 'GET') {
      await route.continue();
      return;
    }
    state.listRequests += 1;
    const response = await route.fetch();
    const json = await response.json();
    if (state.archived && Array.isArray(json.groups)) {
      json.groups = json.groups.map((g: Record<string, unknown>) =>
        g.id === quietGroupId ? { ...g, status: 'archived', last_activity_at: quietTime } : g,
      );
    }
    await route.fulfill({ response, json });
  });

  await page.route(`**/api/v1/groups/${quietGroupId}`, async (route) => {
    if (route.request().method() !== 'GET') {
      await route.continue();
      return;
    }
    const response = await route.fetch();
    const json = await response.json();
    if (state.archived) {
      json.status = 'archived';
      json.last_activity_at = quietTime;
    }
    await route.fulfill({ response, json });
  });

  // The group screen loads through the snapshot, so its group must look quiet too.
  await page.route(`**/api/v1/groups/${quietGroupId}/snapshot`, async (route) => {
    const response = await route.fetch();
    const json = await response.json();
    if (state.archived) {
      json.group = { ...json.group, status: 'archived', last_activity_at: quietTime };
    }
    await route.fulfill({ response, json });
  });

  await page.route(`**/api/v1/groups/${quietGroupId}/expenses`, async (route) => {
    if (route.request().method() !== 'POST') {
      await route.continue();
      return;
    }
    const response = await route.fetch();
    if (response.ok()) {
      state.archived = false;
    }
    await route.fulfill({ response });
  });
}

for (const mode of ['desktop', 'phone'] as const) {
  const isPhone = mode === 'phone';

  test.describe(`${mode} flows`, () => {
    if (!isPhone) {
      test.use({ viewport: { width: 1280, height: 800 }, isMobile: false, hasTouch: false });
    }

    test('no archived groups shows plain Groups heading with count and no tabs', async ({ page, api }) => {
      await api.register();
      await api.createGroup('Lisbon trip');
      await api.createGroup('Kyoto trip');
      const { active } = await listGroupNamesByStatus(api);

      await openHome(page, active[0]);
      await openSidebar(page, isPhone);

      const head = sidebar(page).locator('.sb-section-head');
      await expect(head).toBeVisible();
      await expect(head).not.toHaveClass(/\btabbed\b/);
      await expect(head.locator('.sb-section-label')).toHaveText('Groups');
      await expect(head.locator('.sb-section-count')).toHaveText('2');
      await expect(sidebar(page).locator('.sb-tab')).toHaveCount(0);
      await expect(sidebar(page).locator('.sb-tab-ind')).toHaveCount(0);

      const nav = sidebar(page).locator('nav.group-list[aria-label="Groups"]');
      await expect(nav.getByRole('button', { name: /Lisbon trip/ })).toBeVisible();
      await expect(nav.getByRole('button', { name: /Kyoto trip/ })).toBeVisible();
    });

    test('archive, Undo, unarchive, and archiving the last active group', async ({ page, api }) => {
      await api.register();
      const lisbon = await api.createGroup('Lisbon trip');
      await api.createGroup('Kyoto trip');
      await api.addExpense(lisbon, 'Airport taxi', 2400);
      const { active } = await listGroupNamesByStatus(api);
      const [first, second] = active;

      await openHome(page, first);

      // 1. Open Group Settings -> Archive group is last with "Only hides it for you"
      const settings = await openGroupSettings(page);
      const lastItem = settings.locator('.gs-body > :last-child');
      const archiveBtn = lastItem.getByRole('button', { name: /Archive group/ });
      await expect(archiveBtn).toBeVisible();
      await expect(archiveBtn).toContainText('Only hides it for you');

      // 2. Click Archive group -> opens next active group, shows toast with Undo, sidebar shows tabs with counts
      await archiveBtn.click();
      await expect(settings).toBeHidden();
      await expect(headerTitle(page)).toHaveText(second);
      await expect(archivedChip(page)).toBeHidden();

      const toastRegion = page.getByRole('region', { name: 'Notifications' });
      await expect(toastRegion).toContainText(`${first} archived`);
      const undoBtn = toastRegion.getByRole('button', { name: 'Undo' });
      await expect(undoBtn).toBeVisible();

      await openSidebar(page, isPhone);
      await expect(groupsTab(page)).toHaveAttribute('aria-pressed', 'true');
      await expect(groupsTab(page).locator('.sb-tab-count')).toHaveText('1');
      await expect(archivedTab(page)).toHaveAttribute('aria-pressed', 'false');
      await expect(archivedTab(page).locator('.sb-tab-count')).toHaveText('1');
      await closeSidebar(page, isPhone);

      // 3. Click Undo -> restores group to Groups tab, reopens it, reverts to plain Groups heading
      await undoBtn.click();
      await expect(headerTitle(page)).toHaveText(first);
      await expect(archivedChip(page)).toBeHidden();

      await openSidebar(page, isPhone);
      await expect(sidebar(page).locator('.sb-tab')).toHaveCount(0);
      await expect(sidebar(page).locator('.sb-section-head .sb-section-label')).toHaveText('Groups');
      await expect(sidebar(page).locator('.sb-section-head .sb-section-count')).toHaveText('2');
      await closeSidebar(page, isPhone);

      // 4. Archive again -> browse to Archived tab -> open archived group -> header chip -> Unarchive group
      const settings2 = await openGroupSettings(page);
      await settings2.getByRole('button', { name: /Archive group/ }).click();
      await expect(headerTitle(page)).toHaveText(second);
      await dismissToastIfVisible(page);

      await openSidebar(page, isPhone);
      await archivedTab(page).click();
      await expect(archivedTab(page)).toHaveAttribute('aria-pressed', 'true');
      const archivedNav = sidebar(page).locator('nav.group-list[aria-label="Archived groups"]');
      await archivedNav.getByRole('button', { name: new RegExp(first) }).click();

      await expect(headerTitle(page)).toHaveText(first);
      await expect(archivedChip(page)).toBeVisible();

      const settings3 = await openGroupSettings(page);
      const unarchiveBtn = settings3.getByRole('button', { name: /Unarchive group/ });
      await expect(unarchiveBtn).toBeVisible();
      await unarchiveBtn.click();
      await expect(settings3).toBeHidden();

      await expect(archivedChip(page)).toBeHidden();
      await openSidebar(page, isPhone);
      await expect(sidebar(page).locator('.sb-tab')).toHaveCount(0);
      await expect(sidebar(page).locator('.sb-section-head .sb-section-count')).toHaveText('2');
      await closeSidebar(page, isPhone);

      // 5. Archive all remaining active groups -> last archived group stays open on Archived tab,
      //    and switching to Groups tab shows "No active groups."
      const settings4 = await openGroupSettings(page);
      await settings4.getByRole('button', { name: /Archive group/ }).click();
      await expect(headerTitle(page)).toHaveText(second);
      await dismissToastIfVisible(page);

      const settings5 = await openGroupSettings(page);
      await settings5.getByRole('button', { name: /Archive group/ }).click();
      await expect(settings5).toBeHidden();

      // Last active group stays open on the Archived tab
      await expect(headerTitle(page)).toHaveText(second);
      await expect(archivedChip(page)).toBeVisible();
      await dismissToastIfVisible(page);

      await openSidebar(page, isPhone);
      await expect(archivedTab(page)).toHaveAttribute('aria-pressed', 'true');
      await expect(archivedTab(page).locator('.sb-tab-count')).toHaveText('2');
      await expect(groupsTab(page)).toHaveAttribute('aria-pressed', 'false');
      await expect(groupsTab(page).locator('.sb-tab-count')).toHaveText('0');

      await groupsTab(page).click();
      await expect(groupsTab(page)).toHaveAttribute('aria-pressed', 'true');
      await expect(sidebar(page).locator('.groups-empty')).toHaveText('No active groups.');
      await closeSidebar(page, isPhone);
      await expect(headerTitle(page)).toHaveText(second);
      await expect(archivedChip(page)).toBeVisible();
    });

    test('browsing between Groups and Archived tabs never changes the open group', async ({ page, api }) => {
      await api.register();
      await api.createGroup('Lisbon trip');
      const kyoto = await api.createGroup('Kyoto trip');
      await archiveViaApi(api, kyoto, true);

      await openHome(page, 'Lisbon trip');

      // While an active group is open, switch to Archived and back to Groups
      await openSidebar(page, isPhone);
      await expect(groupsTab(page)).toHaveAttribute('aria-pressed', 'true');
      await expect(sidebar(page).locator('nav.group-list[aria-label="Groups"]')).toContainText('Lisbon trip');

      await archivedTab(page).click();
      await expect(archivedTab(page)).toHaveAttribute('aria-pressed', 'true');
      await expect(sidebar(page).locator('nav.group-list[aria-label="Archived groups"]')).toContainText('Kyoto trip');
      await expect(headerTitle(page)).toHaveText('Lisbon trip');
      await expect(archivedChip(page)).toBeHidden();

      await groupsTab(page).click();
      await expect(groupsTab(page)).toHaveAttribute('aria-pressed', 'true');
      await expect(sidebar(page).locator('nav.group-list[aria-label="Groups"]')).toContainText('Lisbon trip');
      await expect(headerTitle(page)).toHaveText('Lisbon trip');

      // Open the archived group, then browse to Groups tab without changing the open group
      await archivedTab(page).click();
      await sidebar(page)
        .locator('nav.group-list[aria-label="Archived groups"]')
        .getByRole('button', { name: /Kyoto trip/ })
        .click();
      await expect(headerTitle(page)).toHaveText('Kyoto trip');
      await expect(archivedChip(page)).toBeVisible();

      await openSidebar(page, isPhone);
      await expect(archivedTab(page)).toHaveAttribute('aria-pressed', 'true');
      await groupsTab(page).click();
      await expect(groupsTab(page)).toHaveAttribute('aria-pressed', 'true');
      await expect(sidebar(page).locator('nav.group-list[aria-label="Groups"]')).toContainText('Lisbon trip');
      await closeSidebar(page, isPhone);

      await expect(headerTitle(page)).toHaveText('Kyoto trip');
      await expect(archivedChip(page)).toBeVisible();
    });

    test('adding an expense to a quiet group brings it back to Groups', async ({ page, api }) => {
      await api.register();
      await api.createGroup('Active trip');
      const quiet = await api.createGroup('Quiet trip');

      const routeState = { archived: true, listRequests: 0 };
      await setupQuietGroupRoutes(page, quiet.id, routeState);

      await openHome(page, 'Active trip');

      // Open the quiet group from the Archived tab
      await openSidebar(page, isPhone);
      await expect(groupsTab(page).locator('.sb-tab-count')).toHaveText('1');
      await expect(archivedTab(page).locator('.sb-tab-count')).toHaveText('1');
      await archivedTab(page).click();
      await sidebar(page)
        .locator('nav.group-list[aria-label="Archived groups"]')
        .getByRole('button', { name: /Quiet trip/ })
        .click();

      await expect(headerTitle(page)).toHaveText('Quiet trip');
      await expect(archivedChip(page)).toBeVisible();

      // Add an expense via the real UI
      if (isPhone) {
        await openComposer(page);
        await composer(page).getByLabel('Description').fill('Late ramen');
        await composer(page).getByLabel('Amount', { exact: true }).fill('36.50');
        await composer(page).getByRole('button', { name: 'Add expense' }).click();
        await expect(composer(page)).toBeHidden();
        await expect(page.locator('.et-mobile').getByText('Late ramen')).toBeVisible();
      } else {
        await page.getByLabel('Expense title').fill('Late ramen');
        await page.getByLabel('Expense amount').fill('36.50');
        await page.getByLabel('Expense amount').press('Enter');
        await expect(page.getByText('Late ramen').locator('visible=true').first()).toBeVisible();
      }

      // The group returns to active: Archived chip disappears and sidebar moves it back to Groups
      await expect(archivedChip(page)).toBeHidden();
      await openSidebar(page, isPhone);
      await expect(sidebar(page).locator('.sb-tab')).toHaveCount(0);
      await expect(sidebar(page).locator('.sb-section-head .sb-section-label')).toHaveText('Groups');
      await expect(sidebar(page).locator('.sb-section-head .sb-section-count')).toHaveText('2');
      await expect(sidebar(page).locator('nav.group-list[aria-label="Groups"]')).toContainText('Quiet trip');
    });
  });
}

test.describe('desktop-specific archiving behaviors', () => {
  test.use({ viewport: { width: 1280, height: 800 }, isMobile: false, hasTouch: false });

  test('window focus refresh refreshes the group list so a quiet group comes back without reload', async ({
    page,
    api,
  }) => {
    await api.register();
    await api.createGroup('Active trip');
    const quiet = await api.createGroup('Quiet trip');

    const routeState = { archived: true, listRequests: 0 };
    await setupQuietGroupRoutes(page, quiet.id, routeState);

    await openHome(page, 'Active trip');
    await expect(groupsTab(page).locator('.sb-tab-count')).toHaveText('1');
    await expect(archivedTab(page).locator('.sb-tab-count')).toHaveText('1');

    // Background sync is throttled to once every 5s.
    await page.waitForTimeout(5200);
    const listCountBefore = routeState.listRequests;
    routeState.archived = false;

    await page.evaluate(() => window.dispatchEvent(new Event('focus')));

    await expect.poll(() => routeState.listRequests).toBeGreaterThan(listCountBefore);
    await expect(sidebar(page).locator('.sb-tab')).toHaveCount(0);
    await expect(sidebar(page).locator('.sb-section-head .sb-section-count')).toHaveText('2');
    await expect(sidebar(page).locator('nav.group-list[aria-label="Groups"]')).toContainText('Quiet trip');
  });

  test('arrow keys stay within the visible tab and tab click cancels a pending keyboard switch', async ({
    page,
    api,
  }) => {
    await api.register();
    await api.createGroup('Alpha active');
    await api.createGroup('Beta active');
    const gamma = await api.createGroup('Gamma archived');
    const delta = await api.createGroup('Delta archived');
    await archiveViaApi(api, gamma, true);
    await archiveViaApi(api, delta, true);
    const { active } = await listGroupNamesByStatus(api);
    const [firstActive, secondActive] = active;

    await openHome(page, firstActive);

    // Escape closes Balances panel first (when visible on wide desktop), then focuses the sidebar.
    await page.keyboard.press('Escape');
    if (!(await sidebar(page).locator('.sb-section-head.tabbed .sb-kb-hint').isVisible())) {
      await page.keyboard.press('Escape');
    }

    const kbHint = sidebar(page).locator('.sb-section-head.tabbed .sb-kb-hint');
    await expect(kbHint).toBeVisible();
    await expect(kbHint).toContainText('↑↓');
    await expect(kbHint).toContainText('↵');

    // ArrowDown moves to second active group
    await page.keyboard.press('ArrowDown');
    await expect(headerTitle(page)).toHaveText(secondActive);
    await expect(groupsTab(page)).toHaveAttribute('aria-pressed', 'true');

    // Another ArrowDown at the bottom of Groups does NOT jump into Archived groups
    await page.keyboard.press('ArrowDown');
    await page.waitForTimeout(200);
    await expect(headerTitle(page)).toHaveText(secondActive);
    await expect(groupsTab(page)).toHaveAttribute('aria-pressed', 'true');
    await expect(archivedChip(page)).toBeHidden();

    // ArrowUp moves back to first active group
    await page.keyboard.press('ArrowUp');
    await expect(headerTitle(page)).toHaveText(firstActive);

    // Pending switch cancellation: ArrowDown starts the 80ms debounced switch to secondActive,
    // and immediately clicking Archived cancels it so the open group stays firstActive.
    await page.evaluate(() => {
      window.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown', bubbles: true, cancelable: true }));
      const tabs = Array.from(document.querySelectorAll<HTMLButtonElement>('.sidebar .sb-tab'));
      const archBtn = tabs.find((b) => b.textContent?.includes('Archived'));
      archBtn?.click();
    });

    await page.waitForTimeout(250);
    await expect(archivedTab(page)).toHaveAttribute('aria-pressed', 'true');
    await expect(headerTitle(page)).toHaveText(firstActive);
    await expect(archivedChip(page)).toBeHidden();

    // Now focus the sidebar while on Archived tab and verify ArrowDown/ArrowUp stay within Archived
    await waitForTabAnimations(page);
    const archivedRows = sidebar(page).locator('nav.group-list[aria-label="Archived groups"] .group-row .g-name');
    await expect(archivedRows).toHaveCount(2);
    const [firstArchived, secondArchived] = await archivedRows.allInnerTexts();

    await page.keyboard.press('Escape');
    await expect(kbHint).toBeVisible();
    await expect(
      sidebar(page).locator('nav.group-list[aria-label="Archived groups"] .group-row').first(),
    ).toBeFocused();

    await page.keyboard.press('ArrowDown');
    await expect(headerTitle(page)).toHaveText(secondArchived);
    await expect(archivedChip(page)).toBeVisible();

    // Another ArrowDown does not jump into active groups
    await page.keyboard.press('ArrowDown');
    await page.waitForTimeout(200);
    await expect(headerTitle(page)).toHaveText(secondArchived);
    await expect(archivedTab(page)).toHaveAttribute('aria-pressed', 'true');

    // ArrowUp moves back to firstArchived
    await page.keyboard.press('ArrowUp');
    await expect(headerTitle(page)).toHaveText(firstArchived);
    await expect(archivedTab(page)).toHaveAttribute('aria-pressed', 'true');
  });

  test('fast tab clicks leave a single list and accurate underline, and reduced motion is instant', async ({
    page,
    api,
  }) => {
    await api.register();
    await api.createGroup('Active trip');
    const archived = await api.createGroup('Archived trip');
    await archiveViaApi(api, archived, true);

    await openHome(page, 'Active trip');

    // Rapidly alternate tabs, ending on Archived
    for (let i = 0; i < 7; i += 1) {
      await (i % 2 === 0 ? archivedTab(page) : groupsTab(page)).click();
      await page.waitForTimeout(25);
    }

    await waitForTabAnimations(page);
    await expect(sidebar(page).locator('.group-list')).toHaveCount(1);
    await expect(sidebar(page).locator('.group-list.ghost')).toHaveCount(0);
    await expect(archivedTab(page)).toHaveAttribute('aria-pressed', 'true');
    await expectUnderlineAligned(page, archivedTab(page));

    // Rapidly alternate again, ending on Groups
    for (let i = 0; i < 5; i += 1) {
      await (i % 2 === 0 ? groupsTab(page) : archivedTab(page)).click();
      await page.waitForTimeout(25);
    }

    await waitForTabAnimations(page);
    await expect(sidebar(page).locator('.group-list')).toHaveCount(1);
    await expect(sidebar(page).locator('.group-list.ghost')).toHaveCount(0);
    await expect(groupsTab(page)).toHaveAttribute('aria-pressed', 'true');
    await expectUnderlineAligned(page, groupsTab(page));

    // Reduced motion: instant switch, zero ghosts, zero running tab animations
    await page.emulateMedia({ reducedMotion: 'reduce' });

    await archivedTab(page).click();
    await expect(archivedTab(page)).toHaveAttribute('aria-pressed', 'true');
    await expect(sidebar(page).locator('.group-list')).toHaveCount(1);
    await expect(sidebar(page).locator('.group-list.ghost')).toHaveCount(0);
    const runningOnArchive = await sidebar(page).evaluate(() => {
      const els = [document.querySelector('.sidebar .group-list'), document.querySelector('.sidebar .sb-tab-ind')];
      return els.flatMap((el) => (el ? el.getAnimations() : [])).length;
    });
    expect(runningOnArchive).toBe(0);
    await expectUnderlineAligned(page, archivedTab(page));

    await groupsTab(page).click();
    await expect(groupsTab(page)).toHaveAttribute('aria-pressed', 'true');
    await expect(sidebar(page).locator('.group-list')).toHaveCount(1);
    await expect(sidebar(page).locator('.group-list.ghost')).toHaveCount(0);
    const runningOnGroups = await sidebar(page).evaluate(() => {
      const els = [document.querySelector('.sidebar .group-list'), document.querySelector('.sidebar .sb-tab-ind')];
      return els.flatMap((el) => (el ? el.getAnimations() : [])).length;
    });
    expect(runningOnGroups).toBe(0);
    await expectUnderlineAligned(page, groupsTab(page));
  });

  test('⌘K command palette and receipt scanner list active groups before archived groups labelled Archived', async ({
    page,
    api,
  }) => {
    await api.register();
    await api.createGroup('Active Alpha');
    const middleArchived = await api.createGroup('Whistler Trip');
    await api.createGroup('Active Beta');
    await archiveViaApi(api, middleArchived, true);
    const { active } = await listGroupNamesByStatus(api);

    await openHome(page, active[0]);

    // 1. Command Palette (⌘K)
    await page.keyboard.press('Meta+k');
    const palette = sheet(page, 'Command palette');
    await expect(palette).toBeVisible();

    const cpOptions = palette.getByRole('option');
    const cpLabels = await cpOptions.locator('.cp-row-label').allInnerTexts();
    const alphaIdx = cpLabels.indexOf('Active Alpha');
    const betaIdx = cpLabels.indexOf('Active Beta');
    const archivedIdx = cpLabels.indexOf('Whistler Trip');
    expect(alphaIdx).toBeGreaterThanOrEqual(0);
    expect(betaIdx).toBeGreaterThanOrEqual(0);
    expect(archivedIdx).toBeGreaterThanOrEqual(0);
    expect(alphaIdx).toBeLessThan(archivedIdx);
    expect(betaIdx).toBeLessThan(archivedIdx);

    const archivedRow = cpOptions.filter({ hasText: 'Whistler Trip' });
    await expect(archivedRow.locator('.cp-archived-pill')).toHaveText('Archived');
    await expect(cpOptions.filter({ hasText: 'Active Alpha' }).locator('.cp-archived-pill')).toHaveCount(0);
    await expect(cpOptions.filter({ hasText: 'Active Beta' }).locator('.cp-archived-pill')).toHaveCount(0);

    await page.keyboard.press('Escape');
    await expect(palette).toBeHidden();

    // 2. Scan Receipt modal destination group picker
    await sidebar(page).getByRole('button', { name: /Scan receipt/ }).click();
    const scanModal = sheet(page, 'Add items');
    await expect(scanModal).toBeVisible();
    await scanModal.getByRole('tab', { name: 'Enter manually' }).click();

    await scanModal.getByRole('button', { name: 'Destination group' }).click();
    const menu = page.locator('.ps-menu');
    await expect(menu).toBeVisible();

    const menuOptions = menu.getByRole('option');
    const optionTexts = await menuOptions.allInnerTexts();
    const scanAlphaIdx = optionTexts.findIndex((t) => t.includes('Active Alpha'));
    const scanBetaIdx = optionTexts.findIndex((t) => t.includes('Active Beta'));
    const scanArchivedIdx = optionTexts.findIndex((t) => t.includes('Whistler Trip'));
    expect(scanAlphaIdx).toBeGreaterThanOrEqual(0);
    expect(scanBetaIdx).toBeGreaterThanOrEqual(0);
    expect(scanArchivedIdx).toBeGreaterThanOrEqual(0);
    expect(scanAlphaIdx).toBeLessThan(scanArchivedIdx);
    expect(scanBetaIdx).toBeLessThan(scanArchivedIdx);

    await expect(menuOptions.filter({ hasText: 'Whistler Trip' })).toContainText('Archived');
    await expect(menuOptions.filter({ hasText: 'Active Alpha' })).not.toContainText('Archived');
    await expect(menuOptions.filter({ hasText: 'Active Beta' })).not.toContainText('Archived');
  });

  test('slow group load finishing after Unarchive keeps the group active and sign-out dismisses archive Undo toast', async ({
    page,
    api,
  }) => {
    await api.register();
    const activeGroup = await api.createGroup('Roommates');
    const archivedGroup = await api.createGroup('Ski Trip');
    await archiveViaApi(api, archivedGroup, true);

    await openHome(page, activeGroup.name);

    // Read the Ski Trip snapshot while it is still archived, then hold it so refreshActiveGroup stays in flight
    // across Unarchive and finally delivers a genuinely stale "archived" status.
    let releaseSnapshot!: () => void;
    const snapshotBlocked = new Promise<void>((resolve) => {
      releaseSnapshot = resolve;
    });
    let staleStatus!: (status: unknown) => void;
    const staleStatusRead = new Promise<unknown>((resolve) => (staleStatus = resolve));
    let intercepted = false;
    await page.route(`**/api/v1/groups/${archivedGroup.id}/snapshot`, async (route) => {
      if (intercepted) {
        await route.continue();
        return;
      }
      intercepted = true;
      const response = await route.fetch();
      staleStatus((await response.json()).group?.status);
      await snapshotBlocked;
      await route.fulfill({ response });
    });

    await archivedTab(page).click();
    await sidebar(page).locator('.group-row', { hasText: 'Ski Trip' }).click();
    await expect(headerTitle(page)).toHaveText('Ski Trip');
    await expect(archivedChip(page)).toBeVisible();
    expect(await staleStatusRead).toBe('archived');

    // Unarchive while the initial group load is still pending.
    const settings = await openGroupSettings(page);
    await settings.getByRole('button', { name: /Unarchive group/ }).click();
    await expect(archivedChip(page)).toHaveCount(0);

    // Release the delayed initial group load; its stale archived status must NOT revert the UI.
    const delivered = page.waitForResponse((r) => new URL(r.url()).pathname.endsWith(`/groups/${archivedGroup.id}/snapshot`));
    releaseSnapshot();
    await (await delivered).finished();
    // The loading skeleton stays up until refreshActiveGroup has applied that snapshot.
    await expect(page.locator('.et-skeleton-list')).toHaveCount(0);
    await expect(archivedChip(page)).toHaveCount(0);
    await expect(sidebar(page).locator('.sb-tab')).toHaveCount(0);

    // Archive Ski Trip so an Undo toast is visible, then sign out and verify the toast is dismissed.
    const settingsAgain = await openGroupSettings(page);
    await settingsAgain.getByRole('button', { name: /Archive group/ }).click();
    const toastRegion = page.getByRole('region', { name: 'Notifications' });
    await expect(toastRegion).toContainText('Ski Trip archived');

    await sidebar(page).getByRole('button', { name: 'Sign out' }).click();
    await expect(toastRegion).not.toContainText('Ski Trip archived');
  });
});

test.describe('phone 44px touch targets and zero overflow', () => {
  test.use({ viewport: { width: 393, height: 852 }, contextOptions: { reducedMotion: 'reduce' } });

  test('focus refresh reconciles selection when the open group is removed instead of stranding phone on blank screen', async ({
    page,
    api,
  }) => {
    await api.register();
    const first = await api.createGroup('Group Alpha');
    const second = await api.createGroup('Group Beta');

    const openName = await openHome(page);
    const openGroup = openName === first.name ? first : second;
    const otherGroup = openName === first.name ? second : first;

    // Delete the open group behind the scenes (equivalent to seat release / removal), then refocus after throttle.
    await api.call('DELETE', `/groups/${openGroup.id}`);
    await page.waitForTimeout(5200);
    await page.evaluate(() => window.dispatchEvent(new Event('focus')));

    // Should reconcile to the remaining group and keep the phone header & drawer button visible.
    await expect(headerTitle(page)).toHaveText(otherGroup.name);
    await expect(page.getByRole('button', { name: 'Open groups menu' })).toBeVisible();
  });

  test('sidebar tabs and archive/unarchive controls meet 44px tap target and overflow rules', async ({
    page,
    api,
  }) => {
    await api.register();
    await api.createGroup('Lisbon trip');
    const kyoto = await api.createGroup('Kyoto trip');
    await archiveViaApi(api, kyoto, true);

    await openHome(page, 'Lisbon trip');
    await assertNoHorizontalOverflow(page.locator('body'), 'active group page');

    // Sidebar drawer with both Groups and Archived tabs
    await openSidebar(page, true);
    const drawer = sidebar(page);
    for (const [name, tab] of [
      ['Groups tab', groupsTab(page)],
      ['Archived tab', archivedTab(page)],
    ] as const) {
      const box = await tab.boundingBox();
      expect(box, `${name} bounding box`).not.toBeNull();
      expect(box!.width, `${name} width`).toBeGreaterThanOrEqual(44);
      expect(box!.height, `${name} height`).toBeGreaterThanOrEqual(44);
    }
    expect(await badTargets(drawer), 'drawer on Groups tab: bad targets').toEqual([]);
    await assertNoHorizontalOverflow(drawer, 'drawer on Groups tab');

    await archivedTab(page).click();
    await expect(archivedTab(page)).toHaveAttribute('aria-pressed', 'true');
    expect(await badTargets(drawer), 'drawer on Archived tab: bad targets').toEqual([]);
    await assertNoHorizontalOverflow(drawer, 'drawer on Archived tab');
    await closeSidebar(page, true);

    // Group Settings with Archive group button
    const settingsActive = await openGroupSettings(page);
    const archiveBtn = settingsActive.getByRole('button', { name: /Archive group/ });
    const archiveBox = await archiveBtn.boundingBox();
    expect(archiveBox, 'Archive group bounding box').not.toBeNull();
    expect(archiveBox!.width, 'Archive group width').toBeGreaterThanOrEqual(44);
    expect(archiveBox!.height, 'Archive group height').toBeGreaterThanOrEqual(44);
    expect(await badTargets(settingsActive), 'Group settings (active): bad targets').toEqual([]);
    await assertNoHorizontalOverflow(settingsActive, 'Group settings (active)');
    await page.keyboard.press('Escape');
    await expect(settingsActive).toBeHidden();

    // Open archived group -> verify Archived chip causes no overflow -> Group Settings with Unarchive group
    await openSidebar(page, true);
    await archivedTab(page).click();
    await drawer
      .locator('nav.group-list[aria-label="Archived groups"]')
      .getByRole('button', { name: /Kyoto trip/ })
      .click();
    await expect(headerTitle(page)).toHaveText('Kyoto trip');
    await expect(archivedChip(page)).toBeVisible();
    await assertNoHorizontalOverflow(page.locator('body'), 'archived group page');

    const settingsArchived = await openGroupSettings(page);
    const unarchiveBtn = settingsArchived.getByRole('button', { name: /Unarchive group/ });
    const unarchiveBox = await unarchiveBtn.boundingBox();
    expect(unarchiveBox, 'Unarchive group bounding box').not.toBeNull();
    expect(unarchiveBox!.width, 'Unarchive group width').toBeGreaterThanOrEqual(44);
    expect(unarchiveBox!.height, 'Unarchive group height').toBeGreaterThanOrEqual(44);
    expect(await badTargets(settingsArchived), 'Group settings (archived): bad targets').toEqual([]);
    await assertNoHorizontalOverflow(settingsArchived, 'Group settings (archived)');
  });
});
