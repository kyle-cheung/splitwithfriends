import type { Locator, Page } from '@playwright/test';
import type { ItemizedExpenseDetail } from '../src/lib/types';
import { Api, bar, drag, expect, expectBackLeaves, fakeViewport, historyDepth, openApp, settled, sheet, test } from './fixtures';

/** The mobile right panel: Balances and expense detail as shared sheets. */

const balances = (page: Page) => sheet(page, 'Group balances');
const expense = (page: Page) => sheet(page, 'Expense details');
const prompt = (page: Page) => page.getByRole('alertdialog', { name: 'Discard changes?' });
const row = (page: Page, title: string) => page.locator('.et-mobile').getByText(title);
const saveBar = (root: Locator) => root.locator('.claim-save-bar');
const saveClaims = (root: Locator) => saveBar(root).getByRole('button', { name: 'Save', exact: true }).click();
const itemRow = (root: Locator, name: string) => root.locator('.ei-item').filter({ hasText: name });
const shareAmount = (root: Locator, name: string) =>
  root.locator('.ei-person').filter({ hasText: name }).locator('.ei-amt');

async function openBalances(page: Page): Promise<void> {
  await page.getByRole('button', { name: 'Balances', exact: true }).click();
  await expect(balances(page)).toBeVisible();
}

async function openExpense(page: Page, title = 'Groceries'): Promise<void> {
  await row(page, title).click();
  await expect(expense(page)).toBeVisible();
}

async function startEdit(page: Page): Promise<void> {
  await expense(page).getByRole('button', { name: 'Edit', exact: true }).click();
  await expect(expense(page).getByLabel('Title')).toBeVisible();
}

const headerCancel = (page: Page) => expense(page).locator('header').getByRole('button', { name: 'Cancel' });

/** Every way out of a sheet that isn't one of its own buttons. */
const closeRoutes: Record<string, (page: Page, target: Locator) => Promise<unknown>> = {
  Back: (page) => page.goBack(),
  Escape: (page) => page.keyboard.press('Escape'),
  drag: (page, target) => drag(page, target.locator('[data-sheet-handle]'), 320),
  'header drag': (page, target) => drag(page, target.locator('header'), 320),
  backdrop: (page) => page.mouse.click(190, 8),
};

const expenseRoutes = {
  ...closeRoutes,
  'the Expenses button': (page: Page) => expense(page).getByRole('button', { name: 'Expenses' }).click(),
};

const balancesRoutes = {
  ...closeRoutes,
  X: (page: Page) => balances(page).getByRole('button', { name: 'Close balances panel' }).click(),
};

test.describe('from the list', () => {
  test.beforeEach(async ({ page, group }) => {
    void group;
    await openApp(page);
  });

  for (const [how, close] of Object.entries(expenseRoutes)) {
    test(`${how} takes an expense back to the list`, async ({ page }) => {
      await openExpense(page);
      await settled(expense(page));
      await close(page, expense(page));
      await expect(expense(page)).toBeHidden();
      await expect(balances(page)).toBeHidden();
      await expect(bar(page)).toBeVisible();
      await historyDepth(page, 0);
      await expectBackLeaves(page, '/privacy');
    });
  }

  for (const [how, close] of Object.entries(balancesRoutes)) {
    test(`${how} closes Balances`, async ({ page }) => {
      await openBalances(page);
      await settled(balances(page));
      await close(page, balances(page));
      await expect(balances(page)).toBeHidden();
      await expect(bar(page)).toBeVisible();
      await historyDepth(page, 0);
      await expectBackLeaves(page, '/privacy');
    });
  }

  test('an expense opened from the palette also goes back to the list', async ({ page }) => {
    await page.getByRole('button', { name: 'Open groups menu' }).click();
    await page.getByRole('button', { name: 'Open command palette' }).click();
    await sheet(page, 'Command palette').getByRole('textbox').or(page.getByRole('combobox')).first().fill('taxi');
    await page.getByRole('option', { name: /Airport taxi/ }).click();
    await expect(expense(page).getByRole('button', { name: 'Expenses' })).toBeVisible();
    await page.goBack();
    await expect(expense(page)).toBeHidden();
    await expect(balances(page)).toBeHidden();
    await expectBackLeaves(page, '/privacy');
  });

  test('background sync keeps running and the bar stays hidden while a sheet is open', async ({ page, group }) => {
    await openBalances(page);
    await expect(bar(page)).toBeHidden();
    // Syncs are skipped until the last one is five seconds old.
    await page.waitForTimeout(5200);
    const synced = page.waitForRequest(
      (r) => r.method() === 'GET' && new URL(r.url()).pathname === `/api/v1/groups/${group.id}/snapshot`,
    );
    await page.evaluate(() => window.dispatchEvent(new Event('focus')));
    await synced;
  });

  test('changing a paid expense warns first, and Back cancels only the warning', async ({ page, api, group }) => {
    const { expenses } = await api.call<{ expenses: { id: string; title: string }[] }>(
      'GET',
      `/groups/${group.id}/expenses`,
    );
    await api.call('POST', `/groups/${group.id}/settlements`, {
      from_member_id: group.members[1].id,
      to_member_id: group.members[0].id,
      currency: 'CAD',
      amount_minor: 500,
      payment_method: 'cash',
      expense_id: expenses.find((e) => e.title === 'Groceries')!.id,
    });
    await openExpense(page);
    await startEdit(page);
    const amount = expense(page).getByLabel('Amount');
    await amount.fill('60');
    const save = expense(page).getByRole('button', { name: 'Save changes' });
    await save.click();
    const warning = sheet(page, 'Change a paid expense?');
    await expect(warning).toContainText(`${group.members[1].display_name} paid`);
    await historyDepth(page, 2);
    await page.goBack();
    await expect(warning).toBeHidden();
    await expect(amount).toHaveValue('60');
    await save.click();
    await warning.getByRole('button', { name: 'Save anyway' }).click();
    await expect(warning).toBeHidden();
    await expect(expense(page).getByRole('button', { name: 'Edit', exact: true })).toBeVisible();
    await historyDepth(page, 1);
    await page.goBack();
    await expectBackLeaves(page, '/privacy');
  });

  test('deleting returns to the list and Undo brings the expense back', async ({ page }) => {
    await openExpense(page);
    await expense(page).getByRole('button', { name: 'Delete expense' }).click();
    await expect(expense(page)).toBeHidden();
    await expect(balances(page)).toBeHidden();
    await expect(row(page, 'Groceries')).toBeHidden();
    await page.getByRole('button', { name: 'Undo' }).click();
    await expect(row(page, 'Groceries')).toBeVisible();
    await expect(expense(page)).toBeHidden();
    await expectBackLeaves(page, '/privacy');
  });

  test('the Settle dialog over Balances closes on its own', async ({ page }) => {
    await openBalances(page);
    await balances(page).locator('.bp-member-btn').first().click();
    await balances(page).getByRole('button', { name: /^Settle/ }).first().click();
    const dialogs = page.getByRole('dialog');
    await expect(dialogs).toHaveCount(2);
    await page.goBack();
    await expect(dialogs).toHaveCount(1);
    await historyDepth(page, 1);
    await expect(balances(page)).toBeVisible();
    await page.goBack();
    await expect(balances(page)).toBeHidden();
    await expectBackLeaves(page, '/privacy');
  });

  test('"View balances" from an expense swaps the sheet, and one Back returns to the list', async ({
    page,
    api,
    group,
  }) => {
    // Settling an expense offers this when the person is owed money overall.
    await api.addExpense(group, 'Villa', 90000, 1);
    await page.reload();
    await openExpense(page);
    await expense(page).getByRole('button', { name: /^Record settlement/ }).first().click();
    await page.getByRole('button', { name: /view balances/i }).click();
    await expect(balances(page)).toBeVisible();
    await expect(page.getByRole('dialog')).toHaveCount(1);
    await page.goBack();
    await expect(page.getByRole('dialog')).toHaveCount(0);
    await expectBackLeaves(page, '/privacy');
  });

  test('"View balances" asks before dropping a half-filled settlement', async ({ page, api, group }) => {
    // Both people are owed money overall, so settling is allowed but comes with a heads-up.
    await api.addExpense(group, 'Villa', 90000, 1);
    await api.addExpense(group, 'Car', 90000, 0);
    await page.reload();
    await openExpense(page);
    await expense(page).getByRole('button', { name: /^Record settlement/ }).first().click();
    const note = page.getByLabel('Note (optional)');
    await note.fill('Cash');
    await page.getByRole('button', { name: /view balances/i }).click();
    await prompt(page).getByRole('button', { name: 'Keep editing' }).click();
    await expect(note).toHaveValue('Cash');
    await page.getByRole('button', { name: /view balances/i }).click();
    await prompt(page).getByRole('button', { name: 'Discard' }).click();
    await expect(balances(page)).toBeVisible();
  });

  test('Settle modal title and viewer disambiguation match who is paying whom', async ({
    page,
    api,
    group,
  }) => {
    const selfName = group.members[0].display_name;
    const payerName = group.members[1].display_name;
    const otherName = group.members[2].display_name;
    // Expense paid by group.members[1] split across all three members.
    await api.addExpense(group, 'Villa', 90000, 1);
    await page.reload();

    // 1. Someone else paying you (Groceries was paid by self)
    await openExpense(page, 'Groceries');
    const settleOther = expense(page).getByRole('button', {
      name: `Record settlement from ${payerName}`,
    });
    await expect(settleOther).toHaveText('Settle');
    await settleOther.click();
    const modal = sheet(page, 'Settle this expense');
    await expect(modal).toBeVisible();
    await expect(modal.locator('.sm-route-names')).toHaveText(
      new RegExp(`${payerName}\\s+pays\\s+${selfName} \\(you\\)`),
    );
    await expect(modal.getByText('Your payment details')).toBeVisible();
    await expect(modal.getByText("You haven't saved a payment handle yet.")).toBeVisible();
    await expect(modal.getByText(`How did ${payerName} settle?`)).toBeVisible();
    await modal.getByRole('button', { name: 'Cancel' }).click();
    await expect(modal).toBeHidden();
    await expense(page).getByRole('button', { name: 'Expenses' }).click();

    // 2. You paying someone else, and recording on behalf of two other members (Villa was paid by payerName)
    await openExpense(page, 'Villa');
    await expense(page)
      .getByRole('button', { name: `Record settlement from ${selfName} (you)` })
      .click();
    await expect(modal).toBeVisible();
    await expect(modal.locator('.sm-route-names')).toHaveText(
      new RegExp(`${selfName} \\(you\\)\\s+pays\\s+${payerName}`),
    );
    await expect(modal.getByText(`Send payment to ${payerName}`)).toBeVisible();
    await expect(modal.getByText(`${payerName} hasn't saved a payment handle yet.`)).toBeVisible();
    await expect(modal.getByText('How did you settle?')).toBeVisible();
    await modal.getByRole('button', { name: 'Cancel' }).click();
    await expect(modal).toBeHidden();

    await expense(page)
      .getByRole('button', { name: `Record settlement from ${otherName}` })
      .click();
    await expect(modal).toBeVisible();
    await expect(modal.locator('.sm-route-names')).toHaveText(
      new RegExp(`${otherName}\\s+pays\\s+${payerName}`),
    );
    await expect(modal.locator('.sm-route-names')).not.toContainText('(you)');
    await expect(modal.getByText(`Payment details for ${payerName}`)).toBeVisible();
    await expect(modal.getByText(`How did ${otherName} settle?`)).toBeVisible();
  });

  test('header and form controls are at least 44px', async ({ page }) => {
    const tooSmall = (root: Locator, selector: string) =>
      root.locator(selector).evaluateAll((els) =>
        els
          .filter((el) => el.getClientRects().length > 0)
          .map((el) => ({ text: el.textContent?.trim() || el.id, box: el.getBoundingClientRect() }))
          // 43.9: a sheet still sliding can measure 43.99997.
          .filter(({ box }) => box.width < 43.9 || box.height < 43.9)
          .map(({ text, box }) => `${text}: ${box.width}x${box.height}`),
      );
    await openExpense(page);
    expect(await tooSmall(expense(page), 'header button, footer button')).toEqual([]);
    await startEdit(page);
    expect(await tooSmall(expense(page), 'header button, footer button, input:not([type=checkbox]), .ps-trigger')).toEqual([]);
    await page.goBack();
    await openBalances(page);
    expect(await tooSmall(balances(page), 'header button')).toEqual([]);
  });
});

test.describe('editing', () => {
  test.beforeEach(async ({ page, group }) => {
    void group;
    await fakeViewport.install(page);
    await openApp(page);
    await openExpense(page);
    await startEdit(page);
  });

  for (const [how, close] of Object.entries(expenseRoutes)) {
    test(`${how} asks before losing an edit`, async ({ page }) => {
      await expense(page).getByLabel('Title').fill('Changed');
      await settled(expense(page));
      await close(page, expense(page));
      await expect(prompt(page)).toBeVisible();
      await prompt(page).getByRole('button', { name: 'Keep editing' }).click();
      await expect(expense(page).getByLabel('Title')).toHaveValue('Changed');
      await historyDepth(page, 1);
      await close(page, expense(page));
      await prompt(page).getByRole('button', { name: 'Discard' }).click();
      await expect(expense(page)).toBeHidden();
      await expect(row(page, 'Groceries')).toBeVisible();
      await historyDepth(page, 0);
      await expectBackLeaves(page, '/privacy');
    });
  }

  test('Cancel asks only when something changed, and returns to the expense', async ({ page }) => {
    await headerCancel(page).click();
    await expect(prompt(page)).toBeHidden();
    await expect(expense(page).getByRole('button', { name: 'Edit', exact: true })).toBeVisible();

    await startEdit(page);
    const title = expense(page).getByLabel('Title');
    const amount = expense(page).getByLabel('Amount');
    await title.fill('Changed');
    await title.fill('Groceries');
    await amount.fill('60');
    await amount.fill('53.1');
    await headerCancel(page).click();
    await expect(prompt(page)).toBeHidden();

    await startEdit(page);
    await expense(page).getByRole('tab', { name: 'Exact' }).click();
    await headerCancel(page).click();
    await expect(prompt(page)).toBeVisible();
    await page.goBack();
    await expect(prompt(page)).toBeHidden();
    await expect(title).toBeVisible();
    await expense(page).locator('footer').getByRole('button', { name: 'Cancel' }).click();
    await prompt(page).getByRole('button', { name: 'Discard' }).click();
    await expect(expense(page).getByRole('button', { name: 'Edit', exact: true })).toBeVisible();
    await page.goBack();
    await expect(expense(page)).toBeHidden();
    await expectBackLeaves(page, '/privacy');
  });

  test('an untouched form just closes', async ({ page }) => {
    await page.goBack();
    await expect(prompt(page)).toBeHidden();
    await expect(expense(page)).toBeHidden();
  });

  test('nothing closes it while saving, then the saved expense shows', async ({ page }) => {
    let release = () => {};
    const held = new Promise<void>((resolve) => (release = resolve));
    await page.route('**/api/v1/expenses/*', async (route) => {
      if (route.request().method() !== 'PATCH') return route.continue();
      await held;
      await route.continue();
    });
    await expense(page).getByLabel('Title').fill('Weekly shop');
    await expense(page).getByRole('button', { name: 'Save changes' }).click();
    await expect(expense(page).getByText('Saving...')).toBeVisible();
    await expect(headerCancel(page)).toBeDisabled();
    // Typing now would be lost: what's being saved was already read.
    await expect(expense(page).locator('.ei-mobile-form')).toHaveAttribute('inert');
    await page.goBack();
    await page.waitForTimeout(150);
    await page.keyboard.press('Escape');
    await page.mouse.click(190, 8);
    await expect(prompt(page)).toBeHidden();
    await expect(expense(page).getByText('Saving...')).toBeVisible();
    release();
    await expect(expense(page).getByRole('heading', { name: 'Weekly shop' })).toBeVisible();
    await page.goBack();
    await expect(expense(page)).toBeHidden();
    await expectBackLeaves(page, '/privacy');
  });

  test("saving a title keeps an amount someone else changed meanwhile", async ({ page, api, group }) => {
    const expenses = () =>
      api.call<{ expenses: { id: string; title: string; settle_amount_minor: number }[] }>(
        'GET',
        `/groups/${group.id}/expenses`,
      );
    const { id } = (await expenses()).expenses.find((e) => e.title === 'Groceries')!;
    await api.call('PATCH', `/expenses/${id}`, {
      paid_amount_minor: 9000,
      settle_amount_minor: 9000,
      split_type: 'equal',
      split_scope: 'all_group',
      splits: group.members.map((m) => ({ member_id: m.id })),
    });
    await expense(page).getByLabel('Title').fill('Weekly shop');
    await expense(page).getByRole('button', { name: 'Save changes' }).click();
    await expect(expense(page).getByRole('heading', { name: 'Weekly shop' })).toBeVisible();
    const saved = (await expenses()).expenses.find((e) => e.id === id)!;
    expect(saved).toMatchObject({ title: 'Weekly shop', settle_amount_minor: 9000 });
  });

  test('the save bar and the focused field stay above the keyboard', async ({ page }) => {
    await settled(expense(page));
    await expense(page).getByLabel('Date').focus();
    await fakeViewport.set(page, { height: 340 });
    const save = expense(page).getByRole('button', { name: 'Save changes' });
    const date = expense(page).getByLabel('Date');
    await expect
      .poll(async () => {
        const [s, d] = [await save.boundingBox(), await date.boundingBox()];
        return s!.y + s!.height <= 340 && d!.y + d!.height <= s!.y && d!.y > 0;
      })
      .toBe(true);
  });
});

test.describe('itemized', () => {
  test.beforeEach(async ({ page, api, group }) => {
    await api.addItemizedExpense(group, 'Night market');
    // As on iOS when the link took too long to fetch: the tap no longer counts.
    await page.addInitScript(() => {
      navigator.share = () => Promise.reject(new DOMException('', 'NotAllowedError'));
    });
    await openApp(page);
    await openExpense(page, 'Night market');
    await expect(expense(page).getByText('Pho bo tai')).toBeVisible();
  });

  const picker = (page: Page) => page.locator('.ei-picker');
  const menu = (page: Page) => page.getByRole('menu', { name: 'More actions' });
  const photo = (page: Page) => sheet(page, 'Receipt photo');

  const nested: Record<string, { open: (page: Page) => Promise<unknown>; overlay: (page: Page) => Locator }> = {
    'overflow menu': {
      open: (page) => expense(page).getByRole('button', { name: 'More actions' }).click(),
      overlay: menu,
    },
    'receipt photo': {
      open: (page) => expense(page).getByRole('button', { name: 'Receipt', exact: true }).click(),
      overlay: photo,
    },
  };

  for (const [name, { open, overlay }] of Object.entries(nested)) {
    for (const [how, close] of Object.entries({ Back: closeRoutes.Back, Escape: closeRoutes.Escape })) {
      test(`${how} closes only the ${name}`, async ({ page }) => {
        await open(page);
        await expect(overlay(page)).toBeVisible();
        await page.waitForTimeout(150);
        await close(page, overlay(page));
        await expect(overlay(page)).toBeHidden();
        await expect(expense(page)).toBeVisible();
        await historyDepth(page, 1);
        await page.goBack();
        await expect(expense(page)).toBeHidden();
        await expectBackLeaves(page, '/privacy');
      });
    }
  }

  test('deleting from the menu closes everything', async ({ page }) => {
    await nested['overflow menu'].open(page);
    await menu(page).getByRole('menuitem', { name: 'Delete expense' }).click();
    await menu(page).getByRole('menuitem', { name: 'Confirm delete expense?' }).click();
    await expect(expense(page)).toBeHidden();
    await expect(menu(page)).toBeHidden();
    await expect(page.getByRole('button', { name: 'Undo' })).toBeVisible();
    await historyDepth(page, 0);
    await expectBackLeaves(page, '/privacy');
  });

  test('a paid one can still be deleted from the menu', async ({ page, api, group }) => {
    await expense(page).getByRole('button', { name: /^Jay · tap to add/ }).first().click();
    await saveClaims(expense(page));
    await expect(saveBar(expense(page))).toBeHidden();
    await expect(expense(page).getByRole('button', { name: 'Settle', exact: true })).toBeVisible();
    const { expenses } = await api.call<{ expenses: { id: string; title: string }[] }>(
      'GET',
      `/groups/${group.id}/expenses`,
    );
    const [alex, jay] = ['Alex', 'Jay'].map((n) => group.members.find((m) => m.display_name.startsWith(n))!);
    await api.call('POST', `/groups/${group.id}/settlements`, {
      from_member_id: jay.id,
      to_member_id: alex.id,
      currency: 'CAD',
      amount_minor: 500,
      payment_method: 'cash',
      expense_id: expenses.find((e) => e.title === 'Night market')!.id,
    });
    const warning = sheet(page, 'Delete a paid expense?');
    const askToDelete = async () => {
      await nested['overflow menu'].open(page);
      await menu(page).getByRole('menuitem', { name: 'Delete expense' }).click();
      await menu(page).getByRole('menuitem', { name: 'Confirm delete expense?' }).click();
      await expect(warning).toBeVisible();
    };

    await askToDelete();
    await warning.getByRole('button', { name: 'Cancel' }).click({ timeout: 3000 });
    await expect(warning).toBeHidden();
    await expect(expense(page).getByText('Pho bo tai')).toBeVisible();
    await historyDepth(page, 1);

    await askToDelete();
    await warning.getByRole('button', { name: 'Delete anyway' }).click({ timeout: 3000 });
    await expect(expense(page)).toBeHidden();
    await expect(page.getByRole('button', { name: 'Undo' })).toBeVisible();
    await historyDepth(page, 0);
    await expectBackLeaves(page, '/privacy');
  });

  test('"View balances" asks before dropping a half-typed item', async ({ page, api, group }) => {
    // Jay is owed money overall, so paying for one expense comes with a heads-up.
    await api.addExpense(group, 'Villa', 90000, 1);
    await page.reload();
    await openExpense(page, 'Night market');
    await expense(page).getByRole('button', { name: /^Jay · tap to add/ }).first().click();
    await saveClaims(expense(page));
    await expect(saveBar(expense(page))).toBeHidden();
    await expense(page).getByRole('button', { name: 'Add item' }).click();
    const name = expense(page).getByPlaceholder(/item/i).first();
    await name.fill('Mango juice');
    await expense(page).getByRole('button', { name: 'Settle', exact: true }).click();
    await expect(sheet(page, 'Settle this expense')).toBeVisible();
    const viewBalances = page.getByRole('button', { name: /view balances/i });
    await viewBalances.click();
    await prompt(page).getByRole('button', { name: 'Keep editing' }).click();
    await expect(name).toHaveValue('Mango juice');
    await viewBalances.click();
    await prompt(page).getByRole('button', { name: 'Discard' }).click();
    await expect(balances(page)).toBeVisible();
    await expect(page.getByRole('dialog')).toHaveCount(1);
  });

  test('a new item with only its quantity changed asks too', async ({ page }) => {
    await expense(page).getByRole('button', { name: 'Add item' }).click();
    await expense(page).getByLabel('Quantity').fill('3');
    await page.goBack();
    await expect(prompt(page)).toBeVisible();
  });

  test('a half-typed person asks before the menu closes', async ({ page }) => {
    await nested['overflow menu'].open(page);
    await menu(page).getByRole('menuitem', { name: 'Add person' }).click();
    const name = menu(page).locator('input');
    await name.fill('Rob');
    await historyDepth(page, 2);
    await page.goBack();
    await prompt(page).getByRole('button', { name: 'Keep editing' }).click();
    await expect(name).toHaveValue('Rob');
    await page.mouse.click(190, 8);
    await prompt(page).getByRole('button', { name: 'Discard' }).click();
    await expect(menu(page)).toBeHidden();
    await expect(expense(page)).toBeVisible();
  });

  test('a half-typed item asks, and survives switching to edit and back', async ({ page }) => {
    await expense(page).getByRole('button', { name: 'Add item' }).click();
    const name = expense(page).getByPlaceholder(/item/i).first();
    await name.fill('Mango juice');
    await startEdit(page);
    await headerCancel(page).click();
    await expect(prompt(page)).toBeHidden();
    await expect(name).toHaveValue('Mango juice');
    await page.goBack();
    await expect(prompt(page)).toBeVisible();
    // The item row has its own Escape handling, which must not act behind the question.
    await page.keyboard.press('Escape');
    await expect(prompt(page)).toBeHidden();
    await expect(name).toHaveValue('Mango juice');
  });

  test('switching to edit and back keeps the history and items without refetching', async ({ page }) => {
    const historyToggle = expense(page).getByRole('button', { name: /Change History/ });
    await historyToggle.click();
    await expect(historyToggle).toHaveAttribute('aria-expanded', 'true');
    await expect(expense(page).getByText(/created this expense/i)).toBeVisible();

    const requests: string[] = [];
    await page.waitForLoadState('networkidle');
    page.on('request', (r) => requests.push(r.url()));
    await startEdit(page);
    await headerCancel(page).click();
    await expect(expense(page).getByText('Pho bo tai')).toBeVisible();
    await expect(historyToggle).toHaveAttribute('aria-expanded', 'true');
    await expect(expense(page).getByText(/created this expense/i)).toBeVisible();
    expect(requests.filter((url) => url.includes('/api/'))).toEqual([]);
  });

  test('a link that is being reset is never the one shared', async ({ page }) => {
    const share = expense(page).getByRole('button', { name: /share/i }).first();
    const reset = menu(page).getByRole('menuitem', { name: /Reset share link/ });
    const pending: Array<() => void> = [];
    await page.route(/\/share-link(\?|$)/, async (route) => {
      await new Promise<void>((resolve) => pending.push(resolve));
      await route.continue();
    });

    await share.click();
    await expect(share).toBeDisabled();
    await nested['overflow menu'].open(page);
    await expect(reset).toBeDisabled();
    await expect.poll(() => pending.length).toBe(1);
    pending[0]();
    await expect(reset).toBeEnabled();

    await reset.click();
    await expect(share).toBeDisabled();
    await expect.poll(() => pending.length).toBe(2);
    pending[1]();
    await expect(share).toBeEnabled();
    await expect(share).toHaveText('Share'); // Not "Tap to share", which would mean an old link is still held.
  });

  test('the person picker over an expense', async ({ page, api, group }) => {
    // Six or more people swap the row of faces for a picker.
    for (const display_name of ['Mai', 'Linh', 'Tom']) {
      await api.call('POST', `/groups/${group.id}/members`, { display_name });
    }
    await page.reload();
    await openExpense(page, 'Night market');
    await expense(page).locator('.ei-av-plus').first().click();
    await expect(picker(page)).toBeVisible();
    await expect(expense(page)).toBeVisible();
    await page.goBack();
    await expect(picker(page)).toBeHidden();
    await expect(expense(page)).toBeVisible();
    await expense(page).locator('.ei-av-plus').first().click();
    const mai = picker(page).getByRole('menuitemcheckbox', { name: 'Mai' });
    await mai.click();
    await expect(mai).toHaveAttribute('aria-checked', 'true');
    await page.keyboard.press('Escape');
    await expect(picker(page)).toBeHidden();
    await expect(expense(page)).toBeVisible();
    await expect(shareAmount(expense(page), 'Mai')).toHaveText('CA$29.00');
    await saveBar(expense(page)).getByRole('button', { name: 'Discard', exact: true }).click();
    await expect(shareAmount(expense(page), 'Mai')).toHaveText('CA$0.00');
    await historyDepth(page, 1);
    await page.goBack();
    await expect(expense(page)).toBeHidden();
    await expectBackLeaves(page, '/privacy');
  });

  test('Save opens space between Add item and Tax & tip without moving the items', async ({ page }) => {
    const details = expense(page);
    const add = details.getByRole('button', { name: 'Add item', exact: true });
    const tax = details.locator('.ei-extras-row');
    const bar = saveBar(details);
    const top = (locator: Locator) => locator.evaluate((el) => el.getBoundingClientRect().top);
    const bottom = (locator: Locator) => locator.evaluate((el) => el.getBoundingClientRect().bottom);
    await settled(add);
    const originalAdd = await top(add);
    const originalTax = await top(tax);
    await itemRow(details, 'Pho bo tai').getByRole('button', { name: /^Jay · tap to add/ }).click();
    await expect(bar).toBeVisible();
    await settled(bar);
    expect(await top(add)).toBeCloseTo(originalAdd, 0);
    expect(await bottom(add)).toBeLessThan(await top(bar));
    expect(await bottom(bar)).toBeLessThan(await top(tax));
    const openTax = await top(tax);
    expect(openTax).toBeGreaterThan(originalTax);
    await itemRow(details, 'Grilled squid').getByRole('button', { name: /^Jay · tap to add/ }).click();
    await expect(bar).toContainText('2 unsaved changes');
    expect(await top(tax)).toBeCloseTo(openTax, 0);
    // Tapped in place: click() first scrolls the button clear of the sheet's scroll-padding, which a finger doesn't.
    const discard = (await bar.getByRole('button', { name: 'Discard' }).boundingBox())!;
    await page.touchscreen.tap(discard.x + discard.width / 2, discard.y + discard.height / 2);
    await expect(bar).toBeHidden();
    expect(await top(tax)).toBeCloseTo(originalTax, 0);
  });

  test('Discard restores claims and Back asks before leaving a staged edit', async ({ page }) => {
    const details = expense(page);
    const pho = itemRow(details, 'Pho bo tai');
    const claim = pho.getByRole('button', { name: /^Jay · tap to add/ });
    const unclaim = pho.getByRole('button', { name: /^Jay · tap to remove/ });

    await claim.click();
    await expect(unclaim).toHaveAttribute('aria-pressed', 'true');
    await saveBar(details).getByRole('button', { name: 'Discard', exact: true }).click();
    await expect(claim).toHaveAttribute('aria-pressed', 'false');
    await expect(saveBar(details)).toBeHidden();

    await claim.click();
    await page.goBack();
    await expect(prompt(page)).toBeVisible();
    await prompt(page).getByRole('button', { name: 'Keep editing' }).click();
    await expect(unclaim).toHaveAttribute('aria-pressed', 'true');
    await expect(saveBar(details)).toBeVisible();
    await page.goBack();
    await prompt(page).getByRole('button', { name: 'Discard', exact: true }).click();
    await expect(details).toBeHidden();
    await historyDepth(page, 0);
    await openExpense(page, 'Night market');
    await expect(claim).toHaveAttribute('aria-pressed', 'false');
  });
});

test('claim actions stay reachable when scrolling a long receipt', async ({ page, api, group }) => {
  await api.call('POST', `/groups/${group.id}/expenses/itemized`, {
    title: 'Long receipt',
    paid_currency: 'CAD',
    settle_currency: 'CAD',
    paid_by_member_id: group.members[0].id,
    expense_date: '2026-12-28',
    items: Array.from({ length: 24 }, (_, index) => ({
      description: `Dish ${String(index + 1).padStart(2, '0')}`,
      quantity: 1,
      amount_minor: 100,
    })),
  });
  await openApp(page);
  await openExpense(page, 'Long receipt');

  const details = expense(page);
  const staged = saveBar(details);
  const firstClaim = itemRow(details, 'Dish 01').getByRole('button', { name: /^Jay · tap to add/ });
  const lastClaim = itemRow(details, 'Dish 24').getByRole('button', { name: /^Jay · tap to add/ });
  await firstClaim.click();
  await expect(staged).toContainText('1 unsaved change');
  await expect(staged).toBeInViewport({ ratio: 0.99 });
  await expect(lastClaim).not.toBeInViewport();
  await lastClaim.click();
  await expect(staged).toContainText('2 unsaved changes');
  await expect(staged).toBeInViewport({ ratio: 0.99 });
  await expect(itemRow(details, 'Dish 01')).not.toBeInViewport();

  await details.locator('.ei-scroll').evaluate((el) => (el.scrollTop = el.scrollHeight));
  const history = details.getByRole('button', { name: /Change History/ });
  await expect(history).toBeInViewport({ ratio: 0.99 });
  await expect(staged).toBeInViewport({ ratio: 0.99 });
  const barBottom = await staged.evaluate((el) => el.getBoundingClientRect().bottom);
  expect(barBottom).toBeLessThanOrEqual(await history.evaluate((el) => el.getBoundingClientRect().top));

  await staged.getByRole('button', { name: 'Discard', exact: true }).click();
  await expect(staged).toBeHidden();
  await expect(lastClaim).toHaveAttribute('aria-pressed', 'false');

  await lastClaim.click();
  await saveClaims(details);
  await expect(staged).toBeHidden();
  await expect(itemRow(details, 'Dish 24').getByRole('button', { name: /^Jay · tap to remove/ }))
    .toHaveAttribute('aria-pressed', 'true');
});

test('three staged claims update the Breakdown, then Save makes one request and one history entry', async ({
  page,
  api,
  group,
}) => {
  const { id } = await api.addItemizedExpense(group, 'Night market');
  await api.call('POST', `/expenses/${id}/items`, { description: 'Mango juice', quantity: 1, amount_minor: 900 });
  await api.call('PATCH', `/expenses/${id}/itemized`, { tax_minor: 600, tip_minor: 1200 });
  await openApp(page);
  await expect(page.getByRole('button', { name: /Night market/ }).locator('.erm-unclaimed svg')).toBeVisible();
  await openExpense(page, 'Night market');
  const details = expense(page);
  const breakdown = details.locator('.ei-people');
  await expect(breakdown.getByRole('heading', { name: 'Breakdown' })).toBeVisible();
  await expect(shareAmount(details, group.members[0].display_name)).toHaveText('CA$0.00');
  await expect(shareAmount(details, 'Unclaimed')).toHaveText('CA$78.00');
  for (const title of ['Pho bo tai', 'Grilled squid', 'Mango juice']) {
    await expect(itemRow(details, title).getByRole('img', { name: 'Unclaimed', exact: true })).toBeVisible();
  }
  await expect(breakdown.getByText('Tap to assign')).toBeHidden();
  await expect(breakdown.getByRole('button', { name: 'Everyone' })).toBeHidden();
  await expect(breakdown.getByRole('button', { name: /Alex Tester/ })).toBeHidden();
  await breakdown.getByText('Alex Tester').click();
  await expect(saveBar(details)).toBeHidden();

  const history = details.getByRole('region', { name: 'Change History' });
  const events = history.getByRole('listitem');
  await history.getByRole('button', { name: /Change History/ }).click();
  await expect(history.getByText(/created this expense/i)).toBeVisible();
  const previousCount = await events.count();

  const requests: string[] = [];
  page.on('request', (request) => {
    if (request.method() === 'PUT' && request.url().endsWith('/claims')) {
      requests.push(new URL(request.url()).pathname);
    }
  });
  const assignments = [
    ['Pho bo tai', 'Alex Tester', 'CA$37.70', 'CA$29.00 + CA$8.70 tax & tip'],
    ['Grilled squid', 'Jay', 'CA$28.60', 'CA$22.00 + CA$6.60 tax & tip'],
    ['Mango juice', 'Eric', 'CA$11.70', 'CA$9.00 + CA$2.70 tax & tip'],
  ];
  for (const [title, member, amount, description] of assignments) {
    const item = itemRow(details, title);
    await item.getByRole('button', { name: `${member} · tap to add` }).click();
    await expect(item.getByRole('img', { name: 'Unclaimed', exact: true })).toBeHidden();
    await expect(shareAmount(details, member)).toHaveText(amount);
    await expect(breakdown.getByText(description, { exact: true })).toBeVisible();
  }
  await expect(shareAmount(details, 'Unclaimed')).toBeHidden();
  await expect(saveBar(details)).toContainText('3 unsaved changes');
  await expect(events).toHaveCount(previousCount);
  expect(requests).toEqual([]);

  const saved = page.waitForResponse((response) =>
    response.request().method() === 'PUT' && response.url().endsWith(`/expenses/${id}/claims`),
  );
  await saveClaims(details);
  expect((await saved).ok()).toBe(true);
  await expect(saveBar(details)).toBeHidden();
  await expect(events).toHaveCount(previousCount + 1);
  await expect(history.getByText(/updated claims/i)).toHaveText(
    /updated claims on Pho bo tai, Grilled squid, Mango juice/i,
  );
  expect(requests).toEqual([`/api/v1/expenses/${id}/claims`]);

  await page.goBack();
  await expect(details).toBeHidden();
  await expect(page.getByRole('button', { name: /Night market/ })).not.toContainText('unclaimed');
  await openExpense(page, 'Night market');
  for (const [, member, amount] of assignments) {
    await expect(shareAmount(details, member)).toHaveText(amount);
  }
});

test('retrying a failed Save keeps the draft and preserves an intervening claim', async ({ page, api, group }) => {
  const { id } = await api.addItemizedExpense(group, 'Night market');
  const receipt = await api.call<ItemizedExpenseDetail>('GET', `/expenses/${id}/itemized`);
  const phoId = receipt.items.find((item) => item.description === 'Pho bo tai')!.id;
  const ericId = group.members.find((member) => member.display_name === 'Eric')!.id;
  await openApp(page);
  await openExpense(page, 'Night market');
  const details = expense(page);
  await page.route(`**/api/v1/expenses/${id}/claims`, (route) => route.fulfill({
    status: 500,
    json: { error: { code: 'INTERNAL_ERROR', message: 'Save unavailable' } },
  }), { times: 1 });
  const pho = itemRow(details, 'Pho bo tai');
  await pho.getByRole('button', { name: /^Jay · tap to add/ }).click();
  await saveClaims(details);
  await expect(details.getByText('Save unavailable', { exact: true })).toBeVisible();
  await expect(pho.getByRole('button', { name: /^Jay · tap to remove/ })).toHaveAttribute('aria-pressed', 'true');
  await expect(saveBar(details).getByRole('button', { name: 'Save', exact: true })).toBeEnabled();
  await api.call('PUT', `/expenses/${id}/items/${phoId}/claims`, { member_ids: [ericId] });
  await expect(shareAmount(details, 'Eric')).toHaveText('CA$0.00');
  await saveClaims(details);
  await expect(saveBar(details)).toBeHidden();
  await expect(shareAmount(details, 'Jay')).toHaveText('CA$14.50');
  await expect(shareAmount(details, 'Eric')).toHaveText('CA$14.50');
});

test('item removal requires touch confirmation and both Undo actions restore the entire item', async ({
  page,
  api,
  group,
}) => {
  const created = await api.call<ItemizedExpenseDetail>('POST', `/groups/${group.id}/expenses/itemized`, {
    title: 'Night market',
    paid_currency: 'CAD',
    paid_by_member_id: group.members[0].id,
    expense_date: '2026-12-28',
    items: [
      { description: 'Miyabi Omakase', quantity: 3, amount_minor: 6000 },
      { description: 'Green tea', quantity: 1, amount_minor: 500 },
    ],
  });
  const { id } = created.expense;
  const original = created.items.find((item) => item.description === 'Miyabi Omakase')!;
  const claimed = await api.call<ItemizedExpenseDetail>('PUT', `/expenses/${id}/items/${original.id}/claims`, {
    unit_index: 2, member_ids: [group.members[1].id, group.members[2].id],
  });
  const expected = claimed.items.find((item) => item.id === original.id)!;
  await openApp(page);
  await openExpense(page, 'Night market');
  const details = expense(page);
  const item = itemRow(details, 'Miyabi Omakase');
  const remove = item.getByRole('button', { name: 'Remove Miyabi Omakase' });
  const confirm = item.getByRole('button', { name: 'Confirm removal' });

  const expectRestored = async () => {
    await expect(item.getByRole('button', { name: 'Expand 3 units of Miyabi Omakase' })).toBeVisible();
    await expect(item.getByText('CA$60.00', { exact: true })).toBeVisible();
    const saved = await api.call<ItemizedExpenseDetail>('GET', `/expenses/${id}/itemized`);
    const restored = saved.items.find(({ description }) => description === original.description);
    expect(restored).toMatchObject({
      position: original.position,
      quantity: original.quantity,
      amount_minor: original.amount_minor,
      claims: expected.claims!.map(({ member_id, unit_index }) => ({ member_id, unit_index })),
    });
  };
  await remove.tap();
  await expect(confirm).toBeVisible();
  await expect(item).toBeVisible();
  await item.getByRole('button', { name: 'Cancel removal' }).tap();
  await expect(confirm).toBeHidden();
  await expectRestored();

  await remove.tap();
  await confirm.tap();
  await expect(item).toBeHidden();
  await expect(page.getByText('Item removed', { exact: true })).toBeVisible();
  const undo = page.getByRole('button', { name: 'Undo', exact: true });
  await expect(undo).toHaveAttribute('aria-keyshortcuts', 'Z');
  await expect(undo.locator('svg')).toBeVisible();
  await expect(undo).toHaveText('');
  await undo.tap();
  await expectRestored();

  await remove.tap();
  await confirm.tap();
  await expect(item).toBeHidden();
  await expect(page.getByText('Item removed', { exact: true })).toBeVisible();
  await details.getByRole('button', { name: 'Add item' }).click();
  const name = details.getByPlaceholder(/item/i).first();
  await name.press('z');
  await expect(name).toHaveValue('z');
  await expect(item).toBeHidden();
  await details.getByRole('button', { name: 'Cancel', exact: true }).click();
  await page.keyboard.press('z');
  await expectRestored();
});

test('Undo keeps remaining per-unit claims if a claimant left after removal', async ({ page, api, group }) => {
  const former = await api.call<{ id: string }>('POST', `/groups/${group.id}/members`, { display_name: 'Former' });
  const remaining = group.members[1].id;
  const { expense: receipt } = await api.call<ItemizedExpenseDetail>('POST', `/groups/${group.id}/expenses/itemized`, {
    title: 'Night market',
    paid_currency: 'CAD',
    paid_by_member_id: group.members[0].id,
    expense_date: '2026-12-28',
    items: [
      { description: 'Tea', quantity: 2, amount_minor: 600, unit_claimants: { 1: [former.id], 2: [former.id, remaining] } },
      { description: 'Coffee', amount_minor: 200 },
    ],
  });
  await openApp(page);
  await openExpense(page, 'Night market');
  const details = expense(page);
  await details.getByRole('button', { name: 'Remove Tea' }).click();
  await details.getByRole('button', { name: 'Confirm removal' }).click();
  await expect(page.getByText('Item removed')).toBeVisible();
  await api.call('DELETE', `/groups/${group.id}/members/${former.id}`);
  await page.getByRole('button', { name: 'Undo', exact: true }).click();

  await expect(page.getByText('Item restored without claims from former members.')).toBeVisible();
  await expect(itemRow(details, 'Tea').getByRole('img', { name: 'Unclaimed · 1 of 2 left' })).toBeVisible();
  const { items } = await api.call<ItemizedExpenseDetail>('GET', `/expenses/${receipt.id}/itemized`);
  expect(items.map((item) => item.description)).toEqual(['Tea', 'Coffee']);
  expect(items[0].claims).toMatchObject([{ unit_index: 2, member_id: remaining }]);
});

test('a free item is flagged and can be restored after closing the sheet', async ({ page, api, group }) => {
  const detail = await api.call<ItemizedExpenseDetail>('POST', `/groups/${group.id}/expenses/itemized`, {
    title: 'Free snack',
    paid_currency: 'CAD',
    settle_currency: 'CAD',
    paid_by_member_id: group.members[0].id,
    expense_date: '2026-12-28',
    items: [
      { description: 'Coffee', amount_minor: 200, member_ids: [group.members[1].id] },
      { description: 'Cookie', amount_minor: 0 },
    ],
  });
  await openApp(page);
  await expect(page.getByText('Some items unclaimed')).toBeVisible();
  await openExpense(page, 'Free snack');
  await expense(page).getByRole('button', { name: 'Remove Cookie' }).click();
  await expense(page).getByRole('button', { name: 'Confirm removal' }).click();
  await expect(page.getByText('Item removed')).toBeVisible();
  await expense(page).getByRole('button', { name: 'Expenses', exact: true }).click();
  await expect(expense(page)).toBeHidden();
  await page.getByRole('button', { name: 'Undo', exact: true }).click();
  await expect.poll(async () => {
    const restored = await api.call<ItemizedExpenseDetail>('GET', `/expenses/${detail.expense.id}/itemized`);
    return restored.items.map((item) => item.description);
  }).toEqual(['Coffee', 'Cookie']);
});

test('the receipt photo on the public page closes on Back', async ({ api, group, browser, baseURL }) => {
  const { id } = await api.addItemizedExpense(group, 'Night market');
  const { share_token } = await api.call<{ share_token: string }>('POST', `/expenses/${id}/share-link`, {});
  // Someone who only has the link, not the group: members are sent into the app instead.
  const context = await browser.newContext({ extraHTTPHeaders: { 'X-Forwarded-For': '9.9.9.9' } });
  const guest = new Api(context.request, baseURL!);
  await guest.register();
  await guest.call('POST', `/shared/${share_token}/join`, { display_name: 'Nora' });

  const page = await context.newPage();
  await page.goto('/privacy');
  await page.goto(`/e/${share_token}`);
  await expect(page.getByText('Pho bo tai')).toBeVisible();
  await page.getByRole('button', { name: 'Receipt', exact: true }).click();
  await expect(sheet(page, 'Receipt photo')).toBeVisible();
  // Neither is offered here: a guest can only claim for themselves.
  await expect(page.getByRole('button', { name: 'More actions' })).toHaveCount(0);
  await expect(page.locator('.ei-av-plus')).toHaveCount(0);
  await page.goBack();
  await expect(sheet(page, 'Receipt photo')).toBeHidden();
  await expect(page.getByText('Pho bo tai')).toBeVisible();
  await expectBackLeaves(page, '/privacy');
  await context.close();
});

test.describe('desktop', () => {
  test.use({ viewport: { width: 1280, height: 800 }, isMobile: false, hasTouch: false });

  async function inspectReceipt(page: Page, title: string): Promise<void> {
    const row = page.getByRole('row', { name: new RegExp(title) });
    await row.hover();
    await row.getByRole('button', { name: `Open details for ${title}` }).click();
  }

  test('switching receipts replaces the inspector after clean and discarded edits', async ({ page, api, group }) => {
    await api.addItemizedExpense(group, 'Night market');
    await api.addItemizedExpense(group, 'Lunch');
    await openApp(page);
    const panel = page.locator('aside.right-panel');
    await inspectReceipt(page, 'Night market');
    await expect(panel.locator('.ei-title')).toHaveText('Night market');
    await inspectReceipt(page, 'Lunch');
    await expect(panel.locator('.ei-title')).toHaveText('Lunch');
    await itemRow(panel, 'Pho bo tai').getByRole('button', { name: /^Jay · tap to add/ }).click();
    await inspectReceipt(page, 'Night market');
    await prompt(page).getByRole('button', { name: 'Discard', exact: true }).click();
    await expect(panel.locator('.ei-title')).toHaveText('Night market');
    await expect(saveBar(panel)).toBeHidden();
    await expect(itemRow(panel, 'Pho bo tai').getByRole('button', { name: /^Jay · tap to add/ })).toBeVisible();
  });

  test('starting a receipt asks before discarding pending claims', async ({ page, api, group }) => {
    await api.addItemizedExpense(group, 'Night market');
    await openApp(page);
    await inspectReceipt(page, 'Night market');
    const panel = page.locator('aside.right-panel');
    await itemRow(panel, 'Pho bo tai').getByRole('button', { name: /^Jay · tap to add/ }).click();
    const scan = page.getByRole('dialog', { name: 'Add items' });
    await page.keyboard.press('Meta+k');
    await page.getByText('Scan receipt / itemize', { exact: true }).click();
    await prompt(page).getByRole('button', { name: 'Keep editing' }).click();
    await expect(scan).toBeHidden();
    await expect(saveBar(panel)).toHaveText(/1 unsaved change/);

    await page.keyboard.press('r');
    await prompt(page).getByRole('button', { name: 'Discard', exact: true }).click();
    await scan.getByRole('tab', { name: 'Enter manually' }).click();
    await scan.getByPlaceholder('e.g. Izakaya Dinner').fill('Lunch');
    await scan.getByLabel('Item 1 description').fill('Soup');
    await scan.getByLabel('Item 1 total price').fill('7');
    await scan.getByRole('button', { name: 'Save expense' }).click();
    await expect(panel.locator('.ei-title')).toHaveText('Lunch');
    await expect(saveBar(panel)).toBeHidden();
    await expect(itemRow(panel, 'Soup')).toBeVisible();
  });

  test('reloading asks only while claims are unsaved', async ({ page, api, group }) => {
    await api.addItemizedExpense(group, 'Night market');
    await openApp(page);
    const dialogs: string[] = [];
    page.on('dialog', async (dialog) => {
      dialogs.push(dialog.type());
      await dialog.accept();
    });
    const panel = page.locator('aside.right-panel');
    for (const discard of [false, true]) {
      await inspectReceipt(page, 'Night market');
      await itemRow(panel, 'Pho bo tai').getByRole('button', { name: /^Jay · tap to add/ }).click();
      await expect(saveBar(panel)).toBeVisible();
      if (discard) {
        await saveBar(panel).getByRole('button', { name: 'Discard' }).click();
        await expect(saveBar(panel)).toBeHidden();
      }
      await page.reload();
      expect(dialogs).toEqual(['beforeunload']);
    }
  });

  test('the docked panel closes directly from an expense', async ({ page, group }) => {
    void group;
    await openApp(page);
    const length = await page.evaluate(() => history.length);
    const panel = page.locator('aside.right-panel');
    await page.getByRole('row', { name: /Groceries/ }).hover();
    await page.getByRole('button', { name: 'Open details for Groceries' }).click();
    await expect(panel.getByRole('heading', { name: 'Groceries' })).toBeVisible();
    await expect(panel.getByRole('button', { name: 'Edit', exact: true })).toBeHidden();
    await panel.getByRole('button', { name: 'Expenses' }).click();
    await expect(panel).toHaveClass(/collapsed/);
    await expect(panel).toHaveAttribute('aria-hidden', 'true');
    await expect(page.getByRole('dialog')).toHaveCount(0);
    expect(await page.evaluate(() => history.length)).toBe(length);
  });

  test('item actions stay beside the name without shifting the row on hover or confirmation', async ({
    page,
    api,
    group,
  }) => {
    const { id } = await api.addItemizedExpense(group, 'Night market');
    await api.call('POST', `/expenses/${id}/items`, {
      description: 'Miyabi Omakase', quantity: 3, amount_minor: 6000,
    });
    await openApp(page);
    const expenseRow = page.getByRole('row', { name: /Night market/ });
    await expect(expenseRow.getByRole('img', { name: '3 unclaimed items' })).toBeVisible();
    await expenseRow.hover();
    await page.getByRole('button', { name: 'Open details for Night market' }).click();
    const panel = page.locator('aside.right-panel');
    const item = itemRow(panel, 'Miyabi Omakase');
    const name = item.getByText('Miyabi Omakase', { exact: true });
    await expect(name).toBeVisible();
    await page.mouse.move(0, 0);
    const actions = item.locator('.ei-item-actions');
    await expect(actions).toHaveCSS('opacity', '0');
    const positions = () => item.evaluate((element) => {
      const rowBox = element.getBoundingClientRect();
      return ['', '.ei-qty', '.ei-item-amt', '.ei-item-sub'].map((selector) => {
        const { x, y, width, height } = (selector ? element.querySelector(selector)! : element).getBoundingClientRect();
        return [x - rowBox.x, y - rowBox.y, width, height].map(Math.round);
      });
    });
    await expect(item.locator('.ei-item-top > :first-child')).toHaveClass(/ei-unclaimed-icon/);
    const atRest = await positions();
    await name.hover();
    const edit = item.getByRole('button', { name: 'Edit Miyabi Omakase' });
    const remove = item.getByRole('button', { name: 'Remove Miyabi Omakase' });
    await expect(edit).toBeVisible();
    await expect(remove).toBeVisible();
    await expect(actions).toHaveCSS('opacity', '1');
    expect(await positions()).toEqual(atRest);
    const [nameBox, editBox, removeBox] = await Promise.all([name.boundingBox(), edit.boundingBox(), remove.boundingBox()]);
    expect(editBox!.x).toBeGreaterThan(nameBox!.x);
    expect(removeBox!.x).toBeGreaterThan(editBox!.x);
    expect(Math.abs(editBox!.y + editBox!.height / 2 - (nameBox!.y + nameBox!.height / 2))).toBeLessThan(2);

    await page.mouse.move(0, 0);
    await remove.focus();
    await page.keyboard.press('Enter');
    const confirm = item.getByRole('button', { name: 'Confirm removal' });
    await expect(confirm).toBeVisible();
    await expect(confirm).toHaveCSS('color', 'rgb(5, 150, 105)');
    expect(await positions()).toEqual(atRest);
    await item.getByRole('button', { name: 'Cancel removal' }).press('Enter');
    await expect(remove).toBeVisible();
    await expect(confirm).toBeHidden();

    await item.getByRole('button', { name: 'Expand 3 units of Miyabi Omakase' }).click();
    await item.locator('.ei-unit').first().getByRole('button', { name: /^Jay · tap to add/ }).click();
    const partial = item.getByRole('img', { name: 'Unclaimed · 2 of 3 left' });
    await expect(partial).toBeVisible();
    await historyDepth(page, 1);
    await page.goBack();
    await prompt(page).getByRole('button', { name: 'Keep editing' }).click();
    await expect(partial).toBeVisible();
    await page.getByRole('row', { name: /Groceries/ }).hover();
    await page.getByRole('button', { name: 'Open details for Groceries' }).click();
    await prompt(page).getByRole('button', { name: 'Discard', exact: true }).click();
    await expect(panel.getByRole('heading', { name: 'Groceries' })).toBeVisible();
  });
});
