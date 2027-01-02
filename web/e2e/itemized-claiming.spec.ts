import type { Locator, Page } from '@playwright/test';
import { badTargets } from './hitTargets';
import { Api, expect, openApp, settled, sheet, test, type SeededGroup } from './fixtures';

/** The reworked claiming UX: quick circles, tap-to-walk, the rounds grid, inline add/edit, shared-link parity. */

interface SeedItem {
  description: string;
  quantity: number;
  amount_minor: number;
}

async function addExpense(api: Api, group: SeededGroup, title: string, items: SeedItem[]): Promise<string> {
  const { expense } = await api.call<{ expense: { id: string } }>('POST', `/groups/${group.id}/expenses/itemized`, {
    title,
    paid_currency: 'CAD',
    settle_currency: 'CAD',
    paid_by_member_id: group.members[0].id,
    expense_date: '2026-12-28',
    items,
  });
  return expense.id;
}

const itemRow = (root: Locator, name: string) => root.locator('.ei-item').filter({ hasText: name });
const saveBar = (root: Locator) => root.locator('.claim-save-bar');
const personAmt = (root: Locator, name: string) =>
  root.locator('.ei-person').filter({ hasText: name }).locator('.ei-amt').first();
const circle = (item: Locator, name: string) => item.getByRole('button', { name: new RegExp(`^${name} ·`) });
const chip = (btn: Locator) => btn.locator('.ei-av-cnt');
const pip = (item: Locator, name: string, unit: number) =>
  item.locator('.irg').getByRole('button', { name: `${name} · unit ${unit}`, exact: true });
const colHead = (item: Locator, unit: number) =>
  item.locator('.irg').getByRole('button', { name: `Toggle everyone on unit ${unit}`, exact: true });

async function expectChip(btn: Locator, text: string, full = false): Promise<void> {
  await expect(chip(btn)).toHaveText(text);
  if (full) await expect(chip(btn)).toHaveClass(/ei-av-cnt-full/);
  else await expect(chip(btn)).not.toHaveClass(/ei-av-cnt-full/);
}

async function openMobile(page: Page, title: string): Promise<Locator> {
  await openApp(page);
  await page.locator('.et-mobile').getByText(title).click();
  const panel = sheet(page, 'Expense details');
  await expect(panel.locator('.ei-title')).toHaveText(title);
  return panel;
}

async function openDesktop(page: Page, title: string): Promise<Locator> {
  await openApp(page);
  const r = page.getByRole('row', { name: new RegExp(title) });
  await r.hover();
  await r.getByRole('button', { name: `Open details for ${title}` }).click();
  const panel = page.locator('aside.right-panel');
  await expect(panel.locator('.ei-title')).toHaveText(title);
  return panel;
}

async function saveClaims(root: Locator): Promise<void> {
  await saveBar(root).getByRole('button', { name: 'Save', exact: true }).click();
  await expect(saveBar(root)).toBeHidden();
}

test.describe('on mobile', () => {
  test('qty 1 quick toggle stages, unstages and saves', async ({ page, api, group }) => {
    await addExpense(api, group, 'Pho night', [
      { description: 'Pho bo tai', quantity: 1, amount_minor: 2900 },
      { description: 'Grilled squid', quantity: 1, amount_minor: 2200 },
    ]);
    const panel = await openMobile(page, 'Pho night');
    const item = itemRow(panel, 'Pho bo tai');
    const jay = circle(item, 'Jay');
    await expect(jay).toHaveAccessibleName('Jay · tap to add');
    await expect(personAmt(panel, 'Jay')).toHaveText('CA$0.00');
    await expect(personAmt(panel, 'Unclaimed')).toHaveText('CA$51.00');

    await jay.click();
    await expect(jay).toHaveAccessibleName('Jay · tap to remove');
    await expect(personAmt(panel, 'Jay')).toHaveText('CA$29.00');
    await expect(personAmt(panel, 'Unclaimed')).toHaveText('CA$22.00');
    await expect(saveBar(panel)).toContainText('1 unsaved change');

    // Tapping again returns to the server state, so the dock clears without saving.
    await jay.click();
    await expect(jay).toHaveAccessibleName('Jay · tap to add');
    await expect(personAmt(panel, 'Jay')).toHaveText('CA$0.00');
    await expect(saveBar(panel)).toBeHidden();

    await jay.click();
    await saveClaims(panel);
    await expect(jay).toHaveAccessibleName('Jay · tap to remove');
    await expect(personAmt(panel, 'Jay')).toHaveText('CA$29.00');
  });

  test('qty 2 tap-to-walk claims one unit at a time, unclaimed first', async ({ page, api, group }) => {
    await addExpense(api, group, 'Bia night', [{ description: 'Bia hoi', quantity: 2, amount_minor: 600 }]);
    const panel = await openMobile(page, 'Bia night');
    const item = itemRow(panel, 'Bia hoi');
    const alex = circle(item, 'Alex Tester');
    const jay = circle(item, 'Jay');
    await expect(chip(alex)).toHaveCount(0);
    await expect(chip(jay)).toHaveCount(0);

    // The bug this rework fixes: one tap on Alex claims unit 1 only, never both units.
    await alex.click();
    await expectChip(alex, '1');
    await expect(alex).toHaveAccessibleName('Alex Tester · 1 of 2 · tap to add more');
    await expect(chip(jay)).toHaveCount(0);
    await item.getByRole('button', { name: 'Expand 2 units of Bia hoi' }).click();
    await expect(pip(item, 'Alex Tester', 1)).toHaveAttribute('aria-pressed', 'true');
    await expect(pip(item, 'Alex Tester', 2)).toHaveAttribute('aria-pressed', 'false');
    await expect(pip(item, 'Jay', 2)).toHaveAttribute('aria-pressed', 'false');
    await item.getByRole('button', { name: 'Collapse 2 units of Bia hoi' }).click();
    await expect(item.locator('.irg')).toHaveCount(0);

    // Jay's first tap takes the still-unclaimed unit 2, not Alex's unit 1.
    await jay.click();
    await expectChip(jay, '1');
    await item.getByRole('button', { name: 'Expand 2 units of Bia hoi' }).click();
    await expect(pip(item, 'Jay', 1)).toHaveAttribute('aria-pressed', 'false');
    await expect(pip(item, 'Jay', 2)).toHaveAttribute('aria-pressed', 'true');
    await expect(pip(item, 'Alex Tester', 2)).toHaveAttribute('aria-pressed', 'false');
    await item.getByRole('button', { name: 'Collapse 2 units of Bia hoi' }).click();
    await expect(item.locator('.irg')).toHaveCount(0);
    await expect(personAmt(panel, 'Alex Tester')).toHaveText('CA$3.00');
    await expect(personAmt(panel, 'Jay')).toHaveText('CA$3.00');

    // Every unit claimed: Alex's next tap walks onto unit 2 and the badge goes solid.
    await alex.click();
    await expectChip(alex, '2', true);
    await expect(alex).toHaveAccessibleName('Alex Tester · all 2 · tap to clear');
    await expect(personAmt(panel, 'Alex Tester')).toHaveText('CA$4.50');
    await expect(personAmt(panel, 'Jay')).toHaveText('CA$1.50');

    // A third tap on a full circle wraps back to zero for Alex only.
    await alex.click();
    await expect(chip(alex)).toHaveCount(0);
    await expect(alex).toHaveAccessibleName('Alex Tester · tap to add');
    await expectChip(jay, '1');
    await expect(personAmt(panel, 'Alex Tester')).toHaveText('CA$0.00');
    await expect(personAmt(panel, 'Jay')).toHaveText('CA$3.00');
    await expect(personAmt(panel, 'Unclaimed')).toHaveText('CA$3.00');
    await expect(saveBar(panel)).toBeVisible();

    await saveClaims(panel);
    await item.getByRole('button', { name: 'Expand 2 units of Bia hoi' }).click();
    await expect(pip(item, 'Jay', 2)).toHaveAttribute('aria-pressed', 'true');
    await expect(pip(item, 'Alex Tester', 1)).toHaveAttribute('aria-pressed', 'false');
    await expect(pip(item, 'Alex Tester', 2)).toHaveAttribute('aria-pressed', 'false');
  });

  test('inline + adds a person to the strip and Breakdown', async ({ page, api, group }) => {
    await addExpense(api, group, 'Pho night', [{ description: 'Pho bo tai', quantity: 1, amount_minor: 2900 }]);
    const panel = await openMobile(page, 'Pho night');
    const item = itemRow(panel, 'Pho bo tai');

    await item.getByRole('button', { name: 'Add person', exact: true }).click();
    const input = item.getByLabel('New person name');
    await expect(input).toBeVisible();
    await input.fill('Rita');
    await input.press('Enter');

    await expect(circle(item, 'Rita')).toHaveAccessibleName('Rita · tap to add');
    await expect(personAmt(panel, 'Rita')).toHaveText('CA$0.00');
    await circle(item, 'Rita').click();
    await expect(personAmt(panel, 'Rita')).toHaveText('CA$29.00');
    await saveClaims(panel);
    await expect(circle(item, 'Rita')).toHaveAccessibleName('Rita · tap to remove');
  });

  test('inline edit renames, steps quantity and reprices an item', async ({ page, api, group }) => {
    await addExpense(api, group, 'Pho night', [
      { description: 'Pho bo tai', quantity: 1, amount_minor: 2900 },
      { description: 'Grilled squid', quantity: 1, amount_minor: 2200 },
    ]);
    const panel = await openMobile(page, 'Pho night');
    const item = itemRow(panel, 'Pho bo tai');
    await item.hover();
    await item.getByRole('button', { name: 'Edit Pho bo tai' }).click();

    const form = panel.locator('form.ei-add-form');
    await expect(form.getByLabel('Item name')).toHaveValue('Pho bo tai');
    await form.getByLabel('Item name').fill('Pho dac biet');
    await form.getByRole('button', { name: 'Increase qty' }).click();
    await expect(form.getByLabel('Quantity')).toHaveValue('2');
    await expect(form.locator('.ei-add-hint')).toHaveText('CA$14.50 each');
    await form.getByRole('button', { name: 'Increase qty' }).click();
    await expect(form.getByLabel('Quantity')).toHaveValue('3');
    await expect(form.locator('.ei-add-hint')).toHaveText('≈ CA$9.66 each');
    await form.getByRole('button', { name: 'Decrease qty' }).click();
    await expect(form.getByLabel('Quantity')).toHaveValue('2');
    await form.getByLabel('Amount').fill('31');
    await expect(form.locator('.ei-add-hint')).toHaveText('CA$15.50 each');

    await form.getByRole('button', { name: 'Save', exact: true }).click();
    await expect(form).toBeHidden();
    const renamed = itemRow(panel, 'Pho dac biet');
    await expect(renamed.getByRole('button', { name: 'Expand 2 units of Pho dac biet' })).toBeVisible();
    await expect(renamed.locator('.ei-item-price')).toContainText('CA$31.00');
    await expect(renamed.locator('.ei-item-amt')).toHaveText('CA$31.00');
    await expect(renamed.locator('.ei-item-unit')).toHaveText('CA$15.50 ea');
    await expect(renamed.locator('.ei-item-subtext')).toHaveCount(0);
    await expect(personAmt(panel, 'Unclaimed')).toHaveText('CA$53.00');
  });

  test('qty 12 falls back to steppers with full-size targets', async ({ page, api, group }) => {
    await addExpense(api, group, 'Keg night', [{ description: 'Bia hoi keg', quantity: 12, amount_minor: 7200 }]);
    const panel = await openMobile(page, 'Keg night');
    const item = itemRow(panel, 'Bia hoi keg');
    await item.getByRole('button', { name: 'Expand 12 units of Bia hoi keg' }).click();

    const grid = item.locator('.irg');
    await expect(grid).toBeVisible();
    await expect(item.locator('.irg-pip')).toHaveCount(0);
    await expect(grid.locator('.irg-step-row')).toHaveCount(3);
    const jayRow = grid.locator('.irg-step-row').filter({ hasText: 'Jay' });
    await expect(jayRow.locator('.irg-step-count')).toHaveText(/^0\/ 12$/);

    await grid.getByRole('button', { name: 'Add one unit for Jay' }).click();
    await grid.getByRole('button', { name: 'Add one unit for Jay' }).click();
    await expect(jayRow.locator('.irg-step-count')).toHaveText(/^2\/ 12$/);
    await expect(personAmt(panel, 'Jay')).toHaveText('CA$12.00');
    await grid.getByRole('button', { name: 'Remove one unit from Jay' }).click();
    await expect(jayRow.locator('.irg-step-count')).toHaveText(/^1\/ 12$/);
    await expect(personAmt(panel, 'Jay')).toHaveText('CA$6.00');

    await grid.getByRole('button', { name: 'Add one unit for Alex Tester' }).click();
    await expect(personAmt(panel, 'Alex Tester')).toHaveText('CA$6.00');
    await expect(personAmt(panel, 'Unclaimed')).toHaveText('CA$60.00');

    expect(await badTargets(grid), 'stepper targets').toEqual([]);
    const spill = await panel.evaluate((el) =>
      Math.max(document.documentElement.scrollWidth - innerWidth, el.scrollWidth - el.clientWidth),
    );
    expect(spill, 'no sideways scroll').toBeLessThanOrEqual(0);
    await saveClaims(panel);
  });

  test('fixed All pill: 5-member strip fits one line at 360px, uneven unit price stacks under the total', async ({ page, api, group }) => {
    for (const display_name of ['Mai', 'Linh']) {
      await api.call('POST', `/groups/${group.id}/members`, { display_name });
    }
    // 10000 / 3 does not divide evenly, so the per-unit price takes the ≈ form.
    await addExpense(api, group, 'Bia night', [{ description: 'Bia hoi', quantity: 3, amount_minor: 10000 }]);
    await page.setViewportSize({ width: 360, height: 740 });
    const panel = await openMobile(page, 'Bia night');
    const item = itemRow(panel, 'Bia hoi');

    // Per-unit price sits under the line total, right-aligned with it.
    await expect(item.locator('.ei-item-amt')).toHaveText('CA$100.00');
    await expect(item.locator('.ei-item-unit')).toHaveText('≈ CA$33.34 ea');
    // Boxes are compared across elements, so measure once the sheet stops sliding.
    await settled(panel);
    const amtBox = (await item.locator('.ei-item-amt').boundingBox())!;
    const unitBox = (await item.locator('.ei-item-unit').boundingBox())!;
    expect(unitBox.y).toBeGreaterThan(amtBox.y);
    expect(Math.abs(unitBox.x + unitBox.width - (amtBox.x + amtBox.width))).toBeLessThan(2);

    // All five circles, the All pill and the + button share a single line at 360px.
    const pill = item.getByRole('button', { name: 'All', exact: true });
    await expect(pill).toHaveText('All');
    const first = (await circle(item, 'Alex Tester').boundingBox())!;
    const last = (await circle(item, 'Linh').boundingBox())!;
    const pillBox = (await pill.boundingBox())!;
    const plusBox = (await item.getByRole('button', { name: 'Add person', exact: true }).boundingBox())!;
    const centers = [first, last, pillBox, plusBox].map((b) => b.y + b.height / 2);
    for (const center of centers) expect(Math.abs(center - centers[0])).toBeLessThan(2);
    expect(await badTargets(item), 'strip targets at 360px').toEqual([]);

    // Toggling All flips its pressed/filled state only — same label, same card height.
    const heightBefore = (await item.boundingBox())!.height;
    await pill.click();
    await expect(pill).toHaveAttribute('aria-pressed', 'true');
    await expect(pill).toHaveText('All');
    expect((await item.boundingBox())!.height).toBe(heightBefore);
    await pill.click();
    await expect(pill).toHaveAttribute('aria-pressed', 'false');
    await expect(pill).toHaveText('All');
    expect((await item.boundingBox())!.height).toBe(heightBefore);
  });

  test('shared link parity: guest claims qty 1, walks qty 2 and toggles rounds', async ({ api, group, browser, baseURL }) => {
    const created = await api.call<{ expense: { id: string }; items: { id: string; description: string }[] }>(
      'POST',
      `/groups/${group.id}/expenses/itemized`,
      {
        title: 'Night market share',
        paid_currency: 'CAD',
        settle_currency: 'CAD',
        paid_by_member_id: group.members[0].id,
        expense_date: '2026-12-28',
        items: [
          { description: 'Pho bo tai', quantity: 1, amount_minor: 2900 },
          { description: 'Bia hoi', quantity: 2, amount_minor: 600 },
          { description: 'Pitchers', quantity: 5, amount_minor: 2500 },
        ],
      },
    );
    const id = created.expense.id;
    // Jay already holds pitchers round 4, so his row shows up read-only in Maya's grid.
    const pitchersId = created.items.find((i) => i.description === 'Pitchers')!.id;
    const jayId = group.members.find((m) => m.display_name === 'Jay')!.id;
    await api.call('PUT', `/expenses/${id}/claims`, {
      items: [{ item_id: pitchersId, unit_index: 4, member_id: jayId, on: true }],
    });
    const { share_token } = await api.call<{ share_token: string }>('POST', `/expenses/${id}/share-link`, {});
    const context = await browser.newContext({ extraHTTPHeaders: { 'X-Forwarded-For': '9.9.9.42' } });
    const guest = new Api(context.request, baseURL!);
    await guest.call('POST', '/auth/register', {
      name: 'Maya',
      email: `maya-${crypto.randomUUID()}@example.com`,
      password: 'password123!',
    });

    const page = await context.newPage();
    await page.goto('/privacy');
    await page.goto(`/e/${share_token}`);
    await page.getByRole('button', { name: 'I’m new, join as Maya' }).click();
    await expect(page.getByText('Pho bo tai')).toBeVisible();
    await page.getByRole('button', { name: 'Breakdown', exact: true }).click();
    const mayaAmt = page.locator('.ei-person').filter({ hasText: 'Maya' }).locator('.ei-amt');
    await expect(mayaAmt).toHaveText('CA$0.00');
    const share = page.getByRole('region', { name: 'Your share' });
    await expect(share.locator('.share-amt')).toHaveText('CA$0.00');

    // Qty 1 keeps the whole-row tap (including the right-side check circle).
    const pho = itemRow(page, 'Pho bo tai');
    await pho.locator('.ei-sc-check').click();
    await expect(mayaAmt).toHaveText('CA$29.00');
    await expect(share).toContainText('1 unsaved change');

    // Qty 2 walks one unit at a time from Maya's own circle.
    const bia = itemRow(page, 'Bia hoi');
    const maya = circle(bia, 'Maya');
    await expect(maya).toHaveAccessibleName('Maya · tap to add');
    await maya.click();
    await expectChip(maya, '1');
    await maya.click();
    await expectChip(maya, '2', true);
    await expect(mayaAmt).toHaveText('CA$35.00');

    // Qty 5: Maya toggles her own rounds; everyone else's pips and the headers stay read-only.
    const pitchers = itemRow(page, 'Pitchers');
    await pitchers.getByRole('button', { name: 'Expand 5 units of Pitchers' }).click();
    for (const unit of [1, 2, 3]) {
      await pip(pitchers, 'Maya', unit).click();
      await expect(pip(pitchers, 'Maya', unit)).toHaveAttribute('aria-pressed', 'true');
    }
    await expect(pitchers.locator('.irg-row').filter({ hasText: 'Maya' }).locator('.irg-count')).toHaveText('3');
    await expectChip(circle(pitchers, 'Maya'), '3');
    await expect(mayaAmt).toHaveText('CA$50.00');
    const jayPip = pitchers.locator('.irg-row').filter({ hasText: 'Jay' }).locator('.irg-pip').first();
    await expect(jayPip).toHaveClass(/irg-pip--static/);
    expect(await jayPip.evaluate((el) => el.tagName)).toBe('SPAN');
    await expect(
      pitchers.locator('.irg-row').filter({ hasText: 'Jay' }).locator('.irg-pip').nth(3),
    ).toHaveClass(/irg-pip--on/);
    await expect(pitchers.locator('.irg').getByRole('button', { name: 'Jay · unit 4', exact: true })).toHaveCount(0);
    expect(await pitchers.locator('.irg-col').first().evaluate((el) => el.tagName)).toBe('SPAN');

    const saved = page.waitForResponse(
      (r) => r.request().method() === 'PUT' && r.url().endsWith(`/expenses/${id}/claims`),
    );
    await share.getByRole('button', { name: 'Save', exact: true }).click();
    expect((await saved).ok()).toBe(true);
    await expect(share.getByRole('button', { name: 'Save', exact: true })).toHaveCount(0);
    await expect(mayaAmt).toHaveText('CA$50.00');
    await expect(share.locator('.share-amt')).toHaveText('CA$50.00');

    // Saved for real: Maya is a member now, so she can read the expense from the group.
    const stored = await guest.call<{ summary: { members: { member_id: string; total_minor: number }[] }; viewer_member_id: string }>(
      'GET',
      `/expenses/${id}/itemized`,
    );
    expect(stored.summary.members.find((m) => m.member_id === stored.viewer_member_id)?.total_minor).toBe(5000);
    await context.close();
  });
});

test.describe('on desktop', () => {
  test.use({ viewport: { width: 1280, height: 800 }, isMobile: false, hasTouch: false });

  test('hover − chip decrements one unit at a time and clears the dock', async ({ page, api, group }) => {
    await addExpense(api, group, 'Bia night', [{ description: 'Bia hoi', quantity: 2, amount_minor: 600 }]);
    const panel = await openDesktop(page, 'Bia night');
    const item = itemRow(panel, 'Bia hoi');
    const alex = circle(item, 'Alex Tester');

    await alex.click();
    await alex.click();
    await expectChip(alex, '2', true);
    await expect(personAmt(panel, 'Alex Tester')).toHaveText('CA$6.00');

    await alex.hover();
    const dec = item.getByRole('button', { name: 'Remove 1 unit for Alex Tester' });
    await expect(dec).toBeVisible();
    await dec.click();
    await expectChip(alex, '1');
    await expect(alex).toHaveAccessibleName('Alex Tester · 1 of 2 · tap to add more');
    await expect(personAmt(panel, 'Alex Tester')).toHaveText('CA$3.00');
    await expect(personAmt(panel, 'Unclaimed')).toHaveText('CA$3.00');

    // Back to the server state: the chip and the save dock both clear.
    await dec.click();
    await expect(chip(alex)).toHaveCount(0);
    await expect(dec).toHaveCount(0);
    // Removing the last unit unmounts the − chip; focus returns to the circle.
    await expect(alex).toBeFocused();
    await expect(saveBar(panel)).toBeHidden();
    await expect(personAmt(panel, 'Alex Tester')).toHaveText('CA$0.00');
    await expect(personAmt(panel, 'Unclaimed')).toHaveText('CA$6.00');
  });

  test('hovering a neighbour shows only its − badge and parts chips to its left', async ({ page, api, group }) => {
    await addExpense(api, group, 'Bia night', [{ description: 'Bia hoi', quantity: 2, amount_minor: 600 }]);
    const panel = await openDesktop(page, 'Bia night');
    const item = itemRow(panel, 'Bia hoi');
    const alex = circle(item, 'Alex Tester');
    const jay = circle(item, 'Jay');

    await alex.click();
    await alex.click();
    await jay.click();
    await jay.click();
    await expectChip(alex, '2', true);
    await expectChip(jay, '2', true);

    const alexDec = item.getByRole('button', { name: 'Remove 1 unit for Alex Tester' });
    const jayDec = item.getByRole('button', { name: 'Remove 1 unit for Jay' });

    // Jay's circle still holds mouse focus from the clicks above. Hovering Alex must
    // reveal Alex's badge only — never both (the old :focus-within lingered).
    await alex.hover();
    await expect(alexDec).toHaveCSS('opacity', '1');
    await expect(jayDec).toHaveCSS('opacity', '0');

    // Strip order follows (joined_at, id), so either member may sit first. Hovering
    // whichever of the pair is later parts the earlier one by 8px; it stays put itself.
    const labels = await item
      .locator('.ei-av-wrap')
      .evaluateAll((els) => els.map((el) => el.querySelector('.ei-av')?.getAttribute('aria-label') ?? ''));
    const alexIdx = labels.findIndex((l) => l.startsWith('Alex Tester'));
    const jayIdx = labels.findIndex((l) => l.startsWith('Jay'));
    const [earlierIdx, laterIdx] = alexIdx < jayIdx ? [alexIdx, jayIdx] : [jayIdx, alexIdx];
    const earlierWrap = item.locator('.ei-av-wrap').nth(earlierIdx);
    const laterWrap = item.locator('.ei-av-wrap').nth(laterIdx);
    const laterDec = laterIdx === alexIdx ? alexDec : jayDec;
    const earlierDec = laterIdx === alexIdx ? jayDec : alexDec;

    await laterWrap.locator('.ei-av').hover();
    await expect(laterDec).toHaveCSS('opacity', '1');
    await expect(earlierDec).toHaveCSS('opacity', '0');
    // Re-assert the hover each poll: a background sync can replace the node under
    // a stationary cursor, which clears :hover until the next mousemove.
    const laterCircle = laterWrap.locator('.ei-av');
    await expect
      .poll(async () => {
        const b = (await laterCircle.boundingBox())!;
        await page.mouse.move(b.x + b.width / 2, b.y + b.height / 2);
        return earlierWrap.evaluate((el) => getComputedStyle(el).transform);
      })
      .toBe('matrix(1, 0, 0, 1, -8, 0)');
    await expect(laterWrap).toHaveCSS('transform', 'none');
  });

  test('5 pitchers: column headers, individual rounds, drag-paint and column clear', async ({ page, api, group }) => {
    for (const display_name of ['Mai', 'Linh']) {
      await api.call('POST', `/groups/${group.id}/members`, { display_name });
    }
    await addExpense(api, group, 'Fiesta', [{ description: 'Pitchers', quantity: 5, amount_minor: 2500 }]);
    const panel = await openDesktop(page, 'Fiesta');
    const item = itemRow(panel, 'Pitchers');
    await item.getByRole('button', { name: 'Expand 5 units of Pitchers' }).click();
    const grid = item.locator('.irg');
    await expect(grid).toBeVisible();

    // Everyone on rounds 1, 2, 3 from the column headers.
    for (const unit of [1, 2, 3]) {
      await colHead(item, unit).click();
      await expect(colHead(item, unit)).toHaveClass(/irg-col--full/);
      await expect(colHead(item, unit)).toHaveAttribute('aria-pressed', 'true');
    }
    // Three of the five also had rounds 4 and 5.
    for (const name of ['Alex Tester', 'Jay', 'Eric']) {
      for (const unit of [4, 5]) {
        await pip(item, name, unit).click();
        await expect(pip(item, name, unit)).toHaveAttribute('aria-pressed', 'true');
      }
    }
    await expectChip(circle(item, 'Alex Tester'), '5', true);
    await expectChip(circle(item, 'Jay'), '5', true);
    await expectChip(circle(item, 'Eric'), '5', true);
    await expectChip(circle(item, 'Mai'), '3');
    await expectChip(circle(item, 'Linh'), '3');
    await expect(personAmt(panel, 'Alex Tester')).toHaveText('CA$6.36');
    await expect(personAmt(panel, 'Jay')).toHaveText('CA$6.32');
    await expect(personAmt(panel, 'Eric')).toHaveText('CA$6.32');
    await expect(personAmt(panel, 'Mai')).toHaveText('CA$3.00');
    await expect(personAmt(panel, 'Linh')).toHaveText('CA$3.00');
    const conserved = (await panel.locator('.ei-person .ei-amt').allInnerTexts()).reduce(
      (sum, text) => sum + Math.round(parseFloat(text.replace(/[^0-9.\-]/g, '')) * 100),
      0,
    );
    expect(conserved, 'Breakdown conserves the $25.00 bill to the cent').toBe(2500);

    // Drag-paint Mai across rounds 4 and 5 on her own row.
    const from = pip(item, 'Mai', 4);
    const to = pip(item, 'Mai', 5);
    await from.scrollIntoViewIfNeeded();
    const a = (await from.boundingBox())!;
    const b = (await to.boundingBox())!;
    await page.mouse.move(a.x + a.width / 2, a.y + a.height / 2);
    await page.mouse.down();
    await page.mouse.move(b.x + b.width / 2, b.y + b.height / 2, { steps: 6 });
    await page.mouse.up();
    await expect(pip(item, 'Mai', 4)).toHaveAttribute('aria-pressed', 'true');
    await expect(pip(item, 'Mai', 5)).toHaveAttribute('aria-pressed', 'true');
    await expectChip(circle(item, 'Mai'), '5', true);
    await expect(personAmt(panel, 'Mai')).toHaveText('CA$5.50');
    await expect(personAmt(panel, 'Jay')).toHaveText('CA$5.50');

    // A full column header clears everyone from that round.
    await colHead(item, 1).click();
    await expect(colHead(item, 1)).not.toHaveClass(/irg-col--full/);
    await expect(colHead(item, 1)).toHaveAttribute('aria-pressed', 'false');
    await expectChip(circle(item, 'Alex Tester'), '4');
    await expectChip(circle(item, 'Jay'), '4');
    await expectChip(circle(item, 'Eric'), '4');
    await expectChip(circle(item, 'Mai'), '4');
    await expectChip(circle(item, 'Linh'), '2');
    await expect(personAmt(panel, 'Alex Tester')).toHaveText('CA$4.50');
    await expect(personAmt(panel, 'Linh')).toHaveText('CA$2.00');
    await expect(personAmt(panel, 'Unclaimed')).toHaveText('CA$5.00');

    await saveClaims(panel);
    await page.reload();
    const reopened = await openDesktop(page, 'Fiesta');
    const reopenedItem = itemRow(reopened, 'Pitchers');
    await expectChip(circle(reopenedItem, 'Alex Tester'), '4');
    await expectChip(circle(reopenedItem, 'Linh'), '2');
    await expect(personAmt(reopened, 'Alex Tester')).toHaveText('CA$4.50');
  });

  test('computed grid styles, 6+ picker multi-unit walk, and 8-unit synchronized scroll', async ({ page, api, group }) => {
    for (const display_name of ['Mai', 'Linh', 'Tom']) {
      await api.call('POST', `/groups/${group.id}/members`, { display_name });
    }
    await addExpense(api, group, 'Large round', [{ description: 'Beers', quantity: 8, amount_minor: 4000 }]);
    const panel = await openDesktop(page, 'Large round');
    const item = itemRow(panel, 'Beers');

    // 6+ picker walks one unit per click instead of dumping onto all 8 units.
    await item.locator('.ei-av-plus').click();
    const picker = page.locator('.ei-picker');
    await expect(picker).toBeVisible();
    const maiRow = picker.getByRole('menuitemcheckbox', { name: /Mai/ });
    await maiRow.click();
    await expect(maiRow).toContainText('1/8');
    await maiRow.click();
    await expect(maiRow).toContainText('2/8');
    await page.keyboard.press('Escape');
    await expect(picker).toBeHidden();
    await expect(personAmt(panel, 'Mai')).toHaveText('CA$10.00');

    // Expand 8-unit grid: verify computed styles win over button reset and header/row stay aligned on scroll.
    await item.getByRole('button', { name: 'Expand 8 units of Beers' }).click();
    const emptyCol = colHead(item, 3);
    await expect(emptyCol).toHaveClass(/irg-col--empty/);
    await expect(emptyCol).toHaveCSS('color', 'rgb(225, 29, 72)');

    await colHead(item, 1).click();
    await expect(colHead(item, 1)).toHaveClass(/irg-col--full/);
    await expect(colHead(item, 1)).not.toHaveCSS('background-color', 'rgba(0, 0, 0, 0)');

    // Scroll the single matrix container horizontally and assert header 8 aligns with Jay's unit 8 pip.
    const scroller = item.locator('.irg-matrix-scroll');
    await scroller.evaluate((el) => {
      el.scrollLeft = el.scrollWidth;
    });
    const headBox = (await colHead(item, 8).boundingBox())!;
    const pipBox = (await pip(item, 'Jay', 8).boundingBox())!;
    expect(Math.abs(headBox.x + headBox.width / 2 - (pipBox.x + pipBox.width / 2))).toBeLessThan(2);

    // Inline "+ Add person…" inside the rounds grid adds a new member without crashing effects.
    const pageErrors: Error[] = [];
    page.on('pageerror', (err) => pageErrors.push(err));
    await item.locator('.irg-add-btn').click();
    const gridAdd = item.locator('.irg-add-input');
    await expect(gridAdd).toBeVisible();
    await gridAdd.fill('Zed');
    await gridAdd.press('Enter');
    await expect(item.locator('.irg-row').filter({ hasText: 'Zed' })).toBeVisible();
    await expect(panel.locator('.ei-person').filter({ hasText: 'Zed' })).toBeVisible();
    expect(pageErrors).toEqual([]);
  });
});


