import type { Locator, Page } from '@playwright/test';
import { badTargets } from './hitTargets';
import { Api, bar, composer, expect, historyDepth, openApp, openComposer, sheet, test, type SeededGroup } from './fixtures';

/** On phones, everything that can be tapped has at least 44x44px to tap, and nothing scrolls or spills sideways. */

const menu = (page: Page) => page.locator('.ps-menu');
const expense = (page: Page) => sheet(page, 'Expense details');
const balances = (page: Page) => sheet(page, 'Group balances');
const drawer = (page: Page) => page.locator('.sidebar');
const row = (page: Page, title: string) => page.locator('.et-mobile').getByText(title);

/** Soft, so one run lists every screen. */
async function check(name: string, root: Locator, except?: string): Promise<void> {
  await expect(root, name).toBeVisible();
  expect.soft(await badTargets(root, { except }), `${name}: too small or covered`).toEqual([]);
  const spill = await root.evaluate((el) => {
    const page = document.documentElement;
    return Math.max(page.scrollWidth - innerWidth, el === document.body ? 0 : el.scrollWidth - el.clientWidth);
  });
  expect.soft(spill, `${name}: scrolls sideways`).toBeLessThanOrEqual(0);
}

async function back(page: Page, closed: Locator, depth = 0): Promise<void> {
  await page.goBack();
  await expect(closed).toBeHidden();
  await historyDepth(page, depth);
}

/** Someone who only has a link: no session, or an account outside the group. */
async function asGuest(page: Page, baseURL: string, register: boolean): Promise<Api> {
  await page.context().clearCookies();
  const guest = new Api(page.context().request, baseURL);
  if (register) await guest.register();
  return guest;
}

// Screens open and close at once, so nothing here waits on a slide.
test.use({ contextOptions: { reducedMotion: 'reduce' }, actionTimeout: 8_000 });

test.describe('360px wide', () => {
  test.use({ viewport: { width: 360, height: 660 } });

    test('signed-out pages', async ({ page }) => {
      await page.goto('/');
      await expect(page.locator('.phone-screen')).toBeVisible();
      // The phone in the demo is a scaled picture of the app, not something to use.
      await check('landing', page.locator('body'), '.phone-screen');
      await page.goto('/how-it-works');
      await check('how it works', page.locator('body'));
      await page.goto('/login');
      await expect(page.getByLabel('Email address')).toBeVisible();
      await check('sign in', page.locator('body'));
      await page.goto('/signup');
      await expect(page.getByPlaceholder('Your name')).toBeVisible();
      await check('sign up', page.locator('body'));
      await page.goto('/privacy');
      await check('privacy', page.locator('body'));
    });

    test('join page', async ({ page, api, group, baseURL }) => {
      const { invite_token } = await api.call<{ invite_token: string }>('GET', `/groups/${group.id}/invites`);
      await asGuest(page, baseURL!, false);
      await page.goto(`/join/${invite_token}`);
      await expect(page.getByLabel('Email address')).toBeVisible();
      await check('join, signed out', page.locator('body'));
      await asGuest(page, baseURL!, true);
      await page.goto(`/join/${invite_token}`);
      await expect(page.getByRole('button', { name: 'Join as someone new' })).toBeVisible();
      await check('join, picking a seat', page.locator('body'));
      await page.getByRole('button', { name: 'Join as someone new' }).click();
      await expect(page.getByLabel('Display name')).toBeVisible();
      await check('join, as someone new', page.locator('body'));
    });

    test('phone scan page', async ({ page, api, group, baseURL }) => {
      expect(group.id).toBeTruthy();
      const { handoff_path } = await api.call<{ handoff_path: string }>('POST', '/receipt-handoffs');
      await asGuest(page, baseURL!, false);
      await page.goto(handoff_path);
      await expect(page.getByRole('button', { name: 'Choose from library' })).toBeVisible();
      await check('phone scan', page.locator('body'));
    });

    test('shared expense page', async ({ page, api, group, baseURL }) => {
      await api.call('PATCH', '/auth/me', { payment_method: 'venmo', payment_handle: '@alex' });
      const { id } = await api.addItemizedExpense(group, 'Night market');
      await api.call('POST', `/expenses/${id}/items`, { description: 'Bia hoi', quantity: 3, amount_minor: 600 });
      const { share_token } = await api.call<{ share_token: string }>('POST', `/expenses/${id}/share-link`, {});
      const open = async () => {
        await page.goto(`/e/${share_token}`);
        await expect(page.getByText('Pho bo tai')).toBeVisible();
      };
      await asGuest(page, baseURL!, false);
      await open();
      await page.getByRole('button', { name: 'Sign up', exact: true }).click();
      await check('shared expense, signed out', page.locator('body'));
      const guest = await asGuest(page, baseURL!, true);
      await open();
      await check('shared expense, choosing a seat', page.locator('body'));
      // Joining makes a member, who stays on the receipt to claim.
      await page.getByRole('button', { name: /^I’m new, join as/ }).click();
      await expect(page.getByRole('region', { name: 'Your share' })).toBeVisible();
      // The guest is a second Alex Tester: find their own circle.
      const { viewer_member_id } = await guest.call<{ viewer_member_id: string }>('GET', `/shared/${share_token}`);
      await page.locator(`.ei-item:has-text("Pho bo tai") [data-demo="ei-claim-${viewer_member_id}"]`).click();
      await check('shared expense, staged claim', page.locator('body'));
      const claimed = page.waitForResponse((r) => r.request().method() === 'PUT' && r.url().endsWith(`/expenses/${id}/claims`));
      await page.getByRole('button', { name: 'Save', exact: true }).click();
      expect((await claimed).ok()).toBe(true);
      await page.getByRole('button', { name: /^Pay Alex/ }).click();
      await page.locator('.ei-qty').click();
      await check('shared expense, claimed', page.locator('body'));
    });

    test('list, header, drawer and settings', async ({ page, api, group }) => {
      await api.addExpense(group, 'Villa', 90000, 1);
      await openApp(page);
      await check('list', page.locator('body'));

      await page.getByLabel('Open groups menu').click();
      await check('drawer', drawer(page));
      await drawer(page).getByRole('button', { name: 'Open command palette' }).click();
      await check('command palette', sheet(page, 'Command palette'));
      await page.keyboard.press('Escape');
      await historyDepth(page, 0);
      await page.getByLabel('Open groups menu').click();
      await drawer(page).getByText('Alex Tester').click();
      const settings = sheet(page, 'Settings');
      for (const tab of await settings.getByRole('tab').all()) {
        await tab.click();
        await check(`settings, ${await tab.innerText()}`, settings);
      }
      await settings.getByLabel('New token name').fill('Trip CLI');
      await settings.getByRole('button', { name: 'Create token' }).click();
      await expect(settings.getByText('Copy your new API token now')).toBeVisible();
      // The toast would sit on top of what's measured next.
      await page.getByRole('button', { name: 'Dismiss notification' }).click();
      await expect(page.getByRole('button', { name: 'Dismiss notification' })).toBeHidden();
      await check('settings, new token', settings);
      await settings.getByRole('button', { name: 'Dismiss token banner' }).click();
      await back(page, settings);

      await page.getByLabel(/^Group settings/).click();
      await check('group settings', sheet(page, 'Group settings'));
      await back(page, sheet(page, 'Group settings'));
      await page.locator('.gh-emoji-btn').click();
      const emoji = sheet(page, 'Choose group emoji');
      await check('emoji picker', emoji);
      await emoji.getByLabel('Search or paste emoji').fill('\u{1F9A9}');
      await check('emoji picker, searching', emoji);
      await back(page, sheet(page, 'Choose group emoji'));
      await page.getByRole('button', { name: /^Rename group/ }).click();
      await check('renaming the group', page.locator('.group-header'));
      await page.keyboard.press('Escape');

      await page.getByLabel('Invite members').click();
      await check('invite', sheet(page, 'Invite to Lisbon trip'));
      await sheet(page, 'Invite to Lisbon trip').getByLabel('Add people').fill('Rob,');
      await check('invite, with a name', sheet(page, 'Invite to Lisbon trip'));
      await page.goBack();
      await page.getByRole('button', { name: 'Discard' }).click();
      await historyDepth(page, 0);

      await page.getByLabel('Open groups menu').click();
      await drawer(page).getByRole('button', { name: /new group|create group/i }).first().click();
      const create = sheet(page, 'Create group');
      await create.getByLabel('Add friends now').fill('Rob,');
      await check('create group', create);
      await page.goBack();
      await check('discard question', page.getByRole('alertdialog', { name: 'Discard changes?' }));
    });

    test('composer and scan', async ({ page, group }) => {
      expect(group.members).toHaveLength(3);
      await openApp(page);
      await openComposer(page);
      await page.getByLabel('Amount', { exact: true }).fill('60');
      await check('composer', composer(page));
      await page.getByLabel(/^Expense currency/).locator('visible=true').click();
      await check('currency picker', menu(page));
      await menu(page).getByRole('option', { name: 'USD' }).click();
      await composer(page).getByRole('button', { name: /Settle in CAD/ }).click();
      await check('composer, foreign currency', composer(page));
      await page.getByRole('button', { name: /^Split:/ }).click();
      for (const mode of ['Equal', 'Exact', 'Percentage']) {
        await page.getByRole('button', { name: mode, exact: true }).click();
        await check(`split editor, ${mode}`, page.getByRole('dialog'));
      }
      await page.reload();

      await bar(page).getByRole('button', { name: 'Add receipt' }).click();
      await check('add receipt', sheet(page, 'Add receipt'));
      await page.goBack();
      await expect(sheet(page, 'Add receipt')).toBeHidden();

      await page.getByLabel('Open groups menu').click();
      await drawer(page).getByRole('button', { name: 'Scan receipt' }).click();
      const scan = sheet(page, 'Add items');
      await check('scan', scan);
      await scan.getByRole('button', { name: 'Enter by hand' }).click();
      await check('items by hand', scan);
    });

    test('expense, edit, balances and settle', async ({ page, api, group }) => {
      await seedDebts(api, group);
      await openApp(page);
      await row(page, 'Villa').click();
      await check('expense', expense(page));
      await expense(page).getByRole('button', { name: 'Edit', exact: true }).click();
      await expect(expense(page).getByLabel('Title')).toBeVisible();
      for (const tab of ['equal', 'exact', 'percentage']) {
        await expense(page).locator(`[data-split-tab=${tab}]`).click();
        await check(`edit, ${tab}`, expense(page));
      }
      await expense(page).getByLabel('Percentage share for Eric').fill('10');
      await expect(expense(page).locator('.sp-helper-btn')).toBeVisible();
      await check('edit, percentages that do not add up', expense(page));
      await page.goBack();
      await page.getByRole('button', { name: 'Discard' }).click();
      await historyDepth(page, 0);

      await bar(page).getByRole('button', { name: 'Balances' }).click();
      await check('balances', balances(page));
      await balances(page).locator('.bp-recent-toggle').click();
      // One at a time: opening a person closes the last one.
      for (const name of ['You', 'Jay', 'Eric']) {
        await balances(page).locator('.bp-member-btn').filter({ hasText: name }).click();
        await check(`balances, ${name} open`, balances(page));
      }
      await balances(page).getByRole('button', { name: /^Total spend/ }).click();
      await check('balances, total spend open', balances(page));
      await balances(page).locator('.bp-member-btn').filter({ hasText: 'You' }).click();
      await balances(page).getByRole('button', { name: /^Choose currency to settle/ }).first().click();
      await check('balances, choosing a currency', balances(page));
      await balances(page).locator('.bp-mobile-cur-settle').first().click();
      const settle = sheet(page, 'Record settlement');
      for (const pill of await settle.locator('.sm-pill').all()) await pill.click();
      await settle.locator('.sm-pill').first().click();
      await check('settle', settle);
    });

    test('settling more than someone needs to', async ({ page, api, group }) => {
      await api.addExpense(group, 'Villa', 90000, 1);
      await openApp(page);
      await row(page, 'Groceries').click();
      await expense(page).getByRole('button', { name: /^Record settlement/ }).first().click();
      await expect(page.getByRole('button', { name: 'View balances' })).toBeVisible();
      await check('settle, heads-up', page.getByRole('dialog').last());
    });

    test('itemized expense', async ({ page, api, group }) => {
      const { id } = await api.addItemizedExpense(group, 'Night market');
      await api.call('POST', `/expenses/${id}/items`, { description: 'Bia hoi', quantity: 3, amount_minor: 600 });
      await api.call('POST', `/expenses/${id}/items`, { description: 'Pitchers', quantity: 5, amount_minor: 2500 });
      await openApp(page);
      await row(page, 'Night market').click();
      await expect(expense(page).getByText('Pho bo tai')).toBeVisible();
      await expense(page).getByRole('button', { name: 'Expand 3 units of Bia hoi' }).click();
      await expense(page).getByRole('button', { name: 'Jay · unit 1', exact: true }).first().click();
      await check('itemized, staged claim', expense(page));
      const save = expense(page).locator('.claim-save-bar');
      await save.getByRole('button', { name: 'Save', exact: true }).click();
      await expect(save).toBeHidden();
      await expect(expense(page).getByRole('button', { name: 'Settle', exact: true })).toBeVisible();
      await check('itemized', expense(page));
      // A five-unit rounds grid: every pip still gets a full finger at 360px and 393px, with no sideways spill.
      await expense(page).getByRole('button', { name: 'Expand 5 units of Pitchers' }).click();
      await expense(page).locator('.ei-item').filter({ hasText: 'Pitchers' }).getByRole('button', { name: 'Toggle everyone on unit 1' }).click();
      await check('itemized, five-unit rounds', expense(page));
      await save.getByRole('button', { name: 'Save', exact: true }).click();
      await expect(save).toBeHidden();
      await expense(page).getByRole('button', { name: 'More actions' }).click();
      await check('itemized menu', page.getByRole('menu', { name: 'More actions' }));
      await page.keyboard.press('Escape');
      await expense(page).getByRole('button', { name: 'Add item' }).click();
      await expense(page).getByRole('button', { name: /^Tax & tip/ }).click();
      await check('itemized, adding', expense(page));
      await expense(page).locator('.ei-add-actions').getByRole('button', { name: 'Cancel', exact: true }).click();
      await expense(page).getByRole('button', { name: 'Remove Pho bo tai' }).click();
      await check('itemized, confirming a removal', expense(page));
      await expense(page).getByRole('button', { name: 'Cancel removal' }).click();
      await expense(page).getByRole('button', { name: /View receipt/i }).click();
      await check('receipt photo', sheet(page, 'Receipt photo'));
      await page.keyboard.press('Escape');

      // Six or more people swap the row of faces for a picker.
      for (const display_name of ['Mai', 'Linh', 'Tom']) {
        await api.call('POST', `/groups/${group.id}/members`, { display_name });
      }
      await page.reload();
      await row(page, 'Night market').click();
      await check('itemized, six people', expense(page));
      await expense(page).locator('.ei-av-plus').first().click();
      await check('person picker', page.locator('.ei-picker'));
      await page.keyboard.press('Escape');
      await expense(page).getByRole('button', { name: 'More actions' }).click();
      await page.getByRole('menuitem', { name: 'Delete expense' }).click();
      await page.getByRole('menuitem', { name: 'Confirm delete expense?' }).click();
    await expect(page.getByRole('button', { name: 'Undo' })).toBeVisible();
    await check('toast', page.getByRole('region', { name: 'Notifications' }));
  });
});

test.describe('700px wide', () => {
  test.use({ viewport: { width: 700, height: 800 } });

  // Still the phone layout, but with the header's members button and small menus instead of sheets.
  test('members, itemized menu and person picker', async ({ page, api, group }) => {
    for (const display_name of ['Mai', 'Linh', 'Tom']) {
      await api.call('POST', `/groups/${group.id}/members`, { display_name });
    }
    await api.addItemizedExpense(group, 'Night market');
    await openApp(page);
    await check('list', page.locator('body'));
    await page.getByLabel(/^Group members/).click();
    await check('members', sheet(page, 'Members (6)'));
    await back(page, sheet(page, 'Members (6)'));
    await row(page, 'Night market').click();
    await expect(expense(page).getByText('Pho bo tai')).toBeVisible();
    await check('itemized', expense(page));
    await expense(page).getByRole('button', { name: 'More actions' }).click();
    await check('itemized menu', page.getByRole('menu'));
    await page.keyboard.press('Escape');
    await expense(page).locator('.ei-av-plus').first().click();
    await check('person picker', page.locator('.ei-picker'));
  });
});

/** Debts both ways in two currencies, and a settlement to undo. */
async function seedDebts(api: Api, group: SeededGroup): Promise<void> {
  await api.addExpense(group, 'Villa', 90000, 1);
  await api.addExpense(group, 'Boat', 30000, 2);
  await api.call('POST', `/groups/${group.id}/expenses`, {
    title: 'Visas',
    paid_currency: 'USD',
    settle_currency: 'USD',
    paid_amount_minor: 9000,
    settle_amount_minor: 9000,
    paid_by_member_id: group.members[1].id,
    split_type: 'equal',
    split_scope: 'all_group',
    expense_date: '2026-12-28',
    splits: group.members.map((m) => ({ member_id: m.id })),
  });
  await api.call('POST', `/groups/${group.id}/settlements`, {
    from_member_id: group.members[0].id,
    to_member_id: group.members[1].id,
    amount_minor: 1000,
    currency: 'CAD',
    method: 'cash',
  });
}
