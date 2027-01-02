import type { Locator, Page } from '@playwright/test';
import { expect, expectBackLeaves, fakeViewport, openApp, historyDepth, settled, sheet, test } from './fixtures';

/** Settle, invite, create group, settings, scan, payout setup, group settings and members as mobile sheets. */

const prompt = (page: Page) => page.getByRole('alertdialog', { name: 'Discard changes?' });
const menu = (page: Page) => page.locator('.ps-menu');
/** A docked column on desktop, a sheet on a phone. */
const balances = (page: Page) => page.locator('.right-panel, .rp-sheet');
const openDrawer = (page: Page) => page.getByLabel('Open groups menu').click();
async function openSettle(page: Page): Promise<void> {
  await page.getByRole('button', { name: 'Balances', exact: true }).first().click();
  await balances(page).getByText('Jay', { exact: true }).first().click();
  await balances(page).getByRole('button', { name: /settle/i }).first().click();
}

interface Dialog {
  title: string;
  open: (page: Page) => Promise<void>;
  /** Something worth asking about before it's thrown away. */
  fill?: (page: Page, dialog: Locator) => Promise<void>;
}

const dialogs: Record<string, Dialog> = {
  settle: {
    title: 'Record settlement',
    open: openSettle,
    fill: (_, dialog) => dialog.getByLabel('Note (optional)').fill('Handed over cash'),
  },
  invite: {
    title: 'Invite to Lisbon trip',
    open: (page) => page.getByLabel('Invite members').click(),
    fill: (_, dialog) => dialog.getByLabel('Add people').fill('Rob'),
  },
  'create group': {
    title: 'Create group',
    open: async (page) => {
      await openDrawer(page);
      await page.getByRole('button', { name: /new group|create group/i }).first().click();
    },
  },
  settings: {
    title: 'Settings',
    open: async (page) => {
      await openDrawer(page);
      await page.locator('.sidebar').getByText('Alex Tester').click();
    },
  },
  'receipt photo': {
    title: 'Add receipt photo',
    open: (page) => page.getByRole('button', { name: 'Add receipt photo', exact: true }).click(),
  },
  scan: {
    title: 'Add items',
    open: async (page) => {
      await openDrawer(page);
      await page.locator('.sidebar.mobile-open').getByRole('button', { name: 'Scan receipt', exact: true }).click();
    },
  },
};

test('all modal dialogs open as docked bottom sheets and close cleanly when untouched', async ({ page, group }) => {
  expect(group.members).toHaveLength(3);
  await openApp(page);
  for (const [name, { title, open }] of Object.entries(dialogs)) {
    await open(page);
    const dialog = sheet(page, title);
    await expect(dialog, name).toBeVisible();
    await expectDocked(dialog, 393, 660);
    await page.goBack();
    await expect(dialog, name).toBeHidden();
    await expect(prompt(page)).toBeHidden();
    if (name === 'settle') {
      // Settle opened over Balances; close Balances before the next dialog.
      await page.goBack();
      await expect(sheet(page, 'Group balances')).toBeHidden();
    }
    await historyDepth(page, 0);
  }
});

test('modal sheets ask before discarding unsaved edits', async ({ page, group }) => {
  expect(group.members).toHaveLength(3);
  await openApp(page);
  for (const name of ['settle', 'invite'] as const) {
    const { title, open, fill } = dialogs[name];
    await open(page);
    const dialog = sheet(page, title);
    await expect(dialog).toBeVisible();
    await fill!(page, dialog);
    await page.goBack();
    await expect(prompt(page)).toBeVisible();
    await prompt(page).getByRole('button', { name: 'Keep editing' }).click();
    await expect(dialog).toBeVisible();
    await dialog.locator('.sheet-footer button').first().click();
    await prompt(page).getByRole('button', { name: 'Discard' }).click();
    await expect(dialog).toBeHidden();
    if (name === 'settle') {
      await page.goBack();
      await expect(sheet(page, 'Group balances')).toBeHidden();
    }
    await expect(page).toHaveURL(/\/$/);
  }
});

test('payout setup asks once dirty and leaves clean history when skipped', async ({ page, group }) => {
  expect(group.id).toBeTruthy();
  await page.goto('/privacy');
  await page.goto('/?welcome=1');
  const dialog = sheet(page, 'Welcome, Alex');
  await expect(dialog).toBeVisible();
  await settled(dialog);

  await dialog.getByRole('button', { name: 'Default payment method' }).click();
  await menu(page).getByRole('option', { name: 'Venmo' }).click();
  await dialog.locator('#ob-payment-handle').fill('@alex');
  await historyDepth(page, 1);
  await page.goBack();
  await expect(prompt(page)).toBeVisible();
  await prompt(page).getByRole('button', { name: 'Keep editing' }).click();

  await dialog.getByRole('button', { name: 'Skip for now' }).click();
  await prompt(page).getByRole('button', { name: 'Discard' }).click();
  await expect(dialog).toBeHidden();
  await page.waitForTimeout(200);
  await expectBackLeaves(page, '/privacy');
});

test.describe('in the app', () => {
  test.beforeEach(async ({ page, group }) => {
    expect(group.id).toBeTruthy();
    await fakeViewport.install(page);
    await openApp(page);
  });

  test('settle opens over Balances and closing it leaves Balances open', async ({ page }) => {
    await openSettle(page);
    const settle = sheet(page, 'Record settlement');
    await settled(settle);
    const onTop = await settle.evaluate((el) => {
      const r = el.getBoundingClientRect();
      return el.contains(document.elementFromPoint(r.x + r.width / 2, r.y + 80));
    });
    expect(onTop).toBe(true);
    await page.goBack();
    await expect(settle).toBeHidden();
    await expect(balances(page)).toBeInViewport({ ratio: 0.9 });
  });

  test('the settle amount starts filled in and selected', async ({ page }) => {
    await openSettle(page);
    const amount = sheet(page, 'Record settlement').getByLabel('Amount');
    await expect(amount).toBeFocused();
    await expect(amount).toHaveValue(/^\d+\.\d\d$/);
    expect(await amount.evaluate((el: HTMLInputElement) => el.selectionEnd! - el.selectionStart!)).toBeGreaterThan(3);
  });

  test('Back and Escape close a picker inside settle, not settle', async ({ page }) => {
    await openSettle(page);
    const settle = sheet(page, 'Record settlement');
    await settled(settle);
    for (const dismiss of [() => page.goBack(), () => page.keyboard.press('Escape')]) {
      await settle.getByRole('button', { name: 'Other payment method' }).click();
      await expect(menu(page)).toBeVisible();
      await dismiss();
      await expect(menu(page)).toBeHidden();
      await page.waitForTimeout(200);
      await expect(settle).toBeVisible();
      await expect(prompt(page)).toBeHidden();
    }
    // The next Back closes the sheet itself.
    await page.goBack();
    await expect(settle).toBeHidden();
  });

  test('a picker stays inside the area above the keyboard', async ({ page }) => {
    await page.getByLabel(/^Group settings/).click();
    const dialog = sheet(page, 'Group settings');
    await settled(dialog);
    await dialog.getByRole('button', { name: 'Default currency' }).click();
    await expect(page.getByLabel('Filter options')).toBeFocused();
    await fakeViewport.set(page, { height: 320, offsetTop: 60 });
    await expect.poll(async () => bounds(menu(page))).toMatchObject({ insideFrom60To380: true });
    await page.getByLabel('Filter options').fill('yen');
    await expect.poll(async () => bounds(menu(page))).toMatchObject({ insideFrom60To380: true });
    await page.getByRole('option', { name: /JPY/ }).click();
    await expect(dialog.getByRole('button', { name: 'Default currency' })).toContainText('JPY');
  });

  test('the emoji picker in create group stays above the keyboard and closes alone', async ({ page }) => {
    await dialogs['create group'].open(page);
    const dialog = sheet(page, 'Create group');
    await settled(dialog);
    const picker = sheet(page, 'Choose group emoji');
    const trigger = dialog.getByRole('button', { name: 'Choose group emoji' });
    await trigger.click();
    await fakeViewport.set(page, { height: 320, offsetTop: 60 });
    await expect.poll(async () => bounds(picker)).toMatchObject({ insideFrom60To380: true });
    await fakeViewport.set(page, { height: 660, offsetTop: 0 });
    await page.waitForTimeout(100);
    await page.mouse.click(196, 10);
    await expect(picker).toBeHidden();
    await page.waitForTimeout(200);
    await expect(dialog).toBeVisible();
    await trigger.click();
    await picker.locator('.ep-cell').first().click();
    await expect(picker).toBeHidden();
    await expect(dialog).toBeVisible();
    // Choosing an emoji counts as filling the form in.
    await historyDepth(page, 1);
    await page.goBack();
    await expect(prompt(page)).toBeVisible();
  });

  test('Back closes the list of existing expenses, not invite', async ({ page }) => {
    await dialogs.invite.open(page);
    const dialog = sheet(page, 'Invite to Lisbon trip');
    await settled(dialog);
    const tooltip = page.getByRole('tooltip');
    await dialog.getByRole('button', { name: '2 existing expenses' }).click();
    await expect(tooltip).toBeVisible();
    await fakeViewport.set(page, { height: 320, offsetTop: 60 });
    await expect.poll(async () => bounds(tooltip)).toMatchObject({ insideFrom60To380: true });
    await page.goBack();
    await expect(tooltip).toBeHidden();
    await expect(dialog).toBeVisible();
    await page.waitForTimeout(100);
    await page.goBack();
    await expect(dialog).toBeHidden();
  });

  test('settings from the groups drawer takes one Back to return to the list, and one to leave', async ({ page }) => {
    await dialogs.settings.open(page);
    await expect(sheet(page, 'Settings')).toBeVisible();
    await expect(page.locator('.sidebar.mobile-open')).toBeHidden();
    await page.waitForTimeout(200);
    await page.goBack();
    await expect(sheet(page, 'Settings')).toBeHidden();
    await expectBackLeaves(page, '/privacy');
  });

  test('saving the profile leaves nothing to discard', async ({ page }) => {
    await dialogs.settings.open(page);
    const dialog = sheet(page, 'Settings');
    await dialog.getByLabel('Display name').fill('  Alexandra ');
    await dialog.getByRole('button', { name: 'Save profile' }).click();
    await expect(dialog.getByLabel('Display name')).toHaveValue('Alexandra');
    await expect(dialog.getByRole('button', { name: 'Save profile' })).toBeEnabled();
    await page.goBack();
    await expect(dialog).toBeHidden();
    await expect(prompt(page)).toBeHidden();
  });

  test("a new API token isn't lost to a stray swipe, or to saving the profile", async ({ page }) => {
    await dialogs.settings.open(page);
    const dialog = sheet(page, 'Settings');
    await dialog.getByRole('tab', { name: /API Tokens/ }).click();
    await dialog.getByLabel('New token name').fill('Trip CLI');
    await dialog.getByRole('button', { name: 'Create token' }).click();
    await expect(dialog.getByText('Copy your new API token now')).toBeVisible();
    await dialog.getByRole('tab', { name: /Profile/ }).click();
    await dialog.getByRole('button', { name: 'Save profile' }).click();
    await expect(page.getByText('Profile updated')).toBeVisible();
    await dialog.getByRole('tab', { name: /API Tokens/ }).click();
    await expect(dialog.getByText('Copy your new API token now')).toBeVisible();
    await page.goBack();
    await expect(prompt(page)).toBeVisible();
    await prompt(page).getByRole('button', { name: 'Keep editing' }).click();
    await dialog.getByRole('button', { name: 'Dismiss token banner' }).click();
    await page.goBack();
    await expect(dialog).toBeHidden();
  });

  test("create group can't be closed while saving, then closes by itself", async ({ page }) => {
    let respond = () => {};
    const held = new Promise<void>((resolve) => (respond = resolve));
    await page.route('**/api/v1/groups', async (route) => {
      if (route.request().method() === 'POST') await held;
      await route.continue();
    });
    await dialogs['create group'].open(page);
    const dialog = sheet(page, 'Create group');
    await dialog.getByLabel('Group name').fill('Ski week');
    await dialog.getByRole('button', { name: 'Create group' }).click();
    await expect(dialog.getByRole('button', { name: 'Creating...' })).toBeVisible();
    await page.goBack();
    await page.waitForTimeout(300);
    await expect(dialog).toBeVisible();
    respond();
    await expect(dialog).toBeHidden();
    await expect(prompt(page)).toBeHidden();
    await expect(page.getByRole('button', { name: 'Rename group: Ski week' })).toBeVisible();
  });

  test('a discarded group starts empty next time', async ({ page }) => {
    await dialogs['create group'].open(page);
    const dialog = sheet(page, 'Create group');
    await dialog.getByLabel('Group name').fill('Ski week');
    await page.goBack();
    await prompt(page).getByRole('button', { name: 'Discard' }).click();
    await expect(dialog).toBeHidden();
    await page.waitForTimeout(300);
    await dialogs['create group'].open(page);
    await expect(dialog.getByLabel('Group name')).toHaveValue('');
    await page.goBack();
    await expect(dialog).toBeHidden();
  });

  test('items typed by hand ask before being discarded, and saving never asks', async ({ page }) => {
    await dialogs.scan.open(page);
    const dialog = sheet(page, 'Add items');
    await dialog.getByRole('button', { name: 'Enter by hand' }).click();
    await page.waitForTimeout(100);
    await page.goBack();
    await expect(dialog).toBeHidden();
    await page.waitForTimeout(300);

    await dialogs.scan.open(page);
    await dialog.getByRole('button', { name: 'Enter by hand' }).click();
    await dialog.getByLabel('Item 1 description').fill('Ramen');
    await page.goBack();
    await expect(prompt(page)).toBeVisible();
    await prompt(page).getByRole('button', { name: 'Keep editing' }).click();
    await expect(dialog.getByLabel('Item 1 description')).toHaveValue('Ramen');
    await dialog.getByLabel('Expense title').fill('Lunch');
    await dialog.locator('.srm-item-row .srm-money-input').first().fill('18');
    await dialog.getByRole('button', { name: 'Save expense' }).click();
    await expect(dialog).toBeHidden();
    await expect(prompt(page)).toBeHidden();
  });

  test('the camera still opens inside the tap', async ({ page }) => {
    await page.evaluate(() => {
      const click = HTMLInputElement.prototype.click;
      HTMLInputElement.prototype.click = function () {
        document.documentElement.dataset.cameraDuring = window.event?.type ?? 'nothing';
        click.call(this);
      };
    });
    await dialogs['receipt photo'].open(page);
    const capture = sheet(page, 'Add receipt photo');
    await expect(capture).toBeVisible();
    await capture.getByRole('button', { name: 'Take photo' }).click();
    await expect(page.locator('html')).toHaveAttribute('data-camera-during', 'click');
    await page.goBack();
    await expect(capture).toBeHidden();
    await expect(prompt(page)).toBeHidden();
  });

  test('group settings is a sheet with its own Back', async ({ page }) => {
    await page.getByLabel(/^Group settings/).click();
    const dialog = sheet(page, 'Group settings');
    await expectDocked(dialog, 393, 660);
    await dialog.getByRole('radio', { name: 'Exact' }).click();
    await expect(dialog.getByText('Saved')).toBeVisible();
    await dialog.getByRole('button', { name: 'Add currency to group whitelist' }).click();
    await expect(menu(page)).toBeVisible();
    await page.goBack();
    await expect(menu(page)).toBeHidden();
    await expect(dialog).toBeVisible();
    await page.goBack();
    await expect(dialog).toBeHidden();
    await expectBackLeaves(page, '/privacy');
  });

  test('a group setting that fails to save says so after the sheet has closed', async ({ page }) => {
    let respond = () => {};
    const held = new Promise<void>((resolve) => (respond = resolve));
    await page.route('**/api/v1/groups/*', async (route) => {
      if (route.request().method() !== 'PATCH') return route.continue();
      await held;
      await route.abort();
    });
    await page.getByLabel(/^Group settings/).click();
    const dialog = sheet(page, 'Group settings');
    await dialog.getByRole('radio', { name: 'Exact' }).click();
    await historyDepth(page, 1);
    await page.goBack();
    await expect(dialog).toBeHidden();
    respond();
    await expect(page.locator('.toast-msg')).toBeVisible();
  });

  test('invite and settings open without raising the keyboard', async ({ page }) => {
    for (const name of ['invite', 'settings']) {
      await dialogs[name].open(page);
      const dialog = sheet(page, dialogs[name].title);
      await settled(dialog);
      await expect(dialog.locator('input:focus, textarea:focus')).toHaveCount(0);
      expect(await dialog.evaluate((el) => el.contains(document.activeElement))).toBe(true);
      await page.goBack();
      await expect(dialog).toBeHidden();
      await historyDepth(page, 0);
    }
  });

  test('invite stays open while its link is being reset', async ({ page }) => {
    let respond = () => {};
    const held = new Promise<void>((resolve) => (respond = resolve));
    await page.route('**/api/v1/groups/*/invites/rotate', async (route) => {
      await held;
      await route.continue();
    });
    await page.getByLabel('Invite members').click();
    const dialog = sheet(page, 'Invite to Lisbon trip');
    await dialog.getByRole('button', { name: 'Rotate link' }).click();
    await dialog.getByRole('button', { name: 'Confirm rotate?' }).click();
    await expect(dialog.getByRole('button', { name: 'Done' })).toBeDisabled();
    await page.goBack();
    await page.waitForTimeout(300);
    await expect(dialog).toBeVisible();
    respond();
    await expect(dialog.getByRole('button', { name: 'Done' })).toBeEnabled();
  });

  test('members is a sheet that keeps a typed name until told to drop it', async ({ page }) => {
    await page.setViewportSize({ width: 700, height: 800 });
    await page.getByLabel(/^Group members/).click();
    const dialog = sheet(page, 'Members (3)');
    await expectDocked(dialog, 640, 800);
    await dialog.getByLabel('Placeholder member name').fill('Rob');
    await page.goBack();
    await expect(prompt(page)).toBeVisible();
    await prompt(page).getByRole('button', { name: 'Keep editing' }).click();
    await dialog.getByRole('button', { name: 'Add' }).click();
    await expect(sheet(page, 'Members (4)')).toBeVisible();
    await expect(page.getByLabel('Placeholder member name')).toBeEnabled();
    await page.goBack();
    await expect(sheet(page, 'Members (4)')).toBeHidden();
  });
});

test.describe('desktop', () => {
  test.use({ viewport: { width: 1280, height: 800 }, isMobile: false, hasTouch: false });

  test.beforeEach(async ({ page, group }) => {
    expect(group.id).toBeTruthy();
    await openApp(page);
  });

  test('Tab stays inside Invite while its tooltip is pinned', async ({ page }) => {
    await page.getByRole('button', { name: /^Invite/ }).first().click();
    const dialog = page.getByRole('dialog').filter({ has: page.locator('.im-backfill-trigger') });
    await dialog.locator('.im-backfill-trigger').click();
    await expect(page.locator('.im-backfill-tooltip')).toBeVisible();
    for (let i = 0; i < 25; i++) {
      // Safari's plain Tab skips buttons. This is the one that visits everything.
      await page.keyboard.press('Alt+Tab');
      expect(await dialog.evaluate((el) => el.contains(document.activeElement)), `after ${i + 1} tabs`).toBe(true);
    }
  });
});

/** Resting on the bottom edge. Polled, because the sheet slides in. */
async function expectDocked(dialog: Locator, width: number, bottom: number): Promise<void> {
  await expect
    .poll(async () => {
      const box = (await dialog.boundingBox())!;
      return [box.width, Math.round(box.y + box.height)];
    })
    .toEqual([width, bottom]);
}

async function bounds(target: Locator): Promise<{ insideFrom60To380: boolean; top: number; bottom: number }> {
  const box = (await target.boundingBox())!;
  const bottom = box.y + box.height;
  return { insideFrom60To380: box.y >= 60 && bottom <= 380 && box.height > 60, top: box.y, bottom };
}
