import type { Locator, Page } from '@playwright/test';
import { expect, test, type Api, type Member } from './fixtures';

/**
 * The desktop table's `Your share` cell: an unsigned amount over a quiet label, for the viewer, who is Alex. It
 * describes one expense; who owes whom is a balance and lives in the balances panel.
 */

test.use({ viewport: { width: 1280, height: 800 }, hasTouch: false, isMobile: false });

interface Row {
  title: string;
  payer?: string;
  /** Minor units by member name. The total is their sum. */
  shares: Record<string, number>;
}

class Trip {
  private constructor(
    private api: Api,
    private id: string,
    private members: Member[],
  ) {}

  static async start(api: Api, friends: string[]): Promise<Trip> {
    await api.register();
    const created = await api.call<{ id?: string; group?: { id: string } }>('POST', '/groups', {
      name: 'Hanoi',
      default_currency: 'CAD',
      available_currencies: ['CAD', 'USD'],
      initial_members: friends,
    });
    const id = (created.group?.id ?? created.id)!;
    const { members } = await api.call<{ members: Member[] }>('GET', `/groups/${id}/members`);
    return new Trip(api, id, members);
  }

  private memberId(name: string): string {
    return this.members.find((m) => m.display_name.startsWith(name))!.id;
  }

  async add({ title, payer = 'Alex', shares }: Row): Promise<string> {
    const entries = Object.entries(shares);
    const { id } = await this.api.call<{ id: string }>('POST', `/groups/${this.id}/expenses`, {
      title,
      paid_currency: 'CAD',
      paid_amount_minor: entries.reduce((sum, [, minor]) => sum + minor, 0),
      settle_currency: 'CAD',
      paid_by_member_id: this.memberId(payer),
      split_type: 'exact',
      split_scope: 'selected_members',
      expense_date: '2026-12-28',
      splits: entries.map(([name, minor]) => ({ member_id: this.memberId(name), share_minor: minor })),
    });
    return id;
  }

  async addItemized(title: string, payer: string, claims: string[][]): Promise<void> {
    const { expense, items } = await this.api.call<{ expense: { id: string }; items: { id: string }[] }>(
      'POST',
      `/groups/${this.id}/expenses/itemized`,
      {
        title,
        paid_currency: 'CAD',
        settle_currency: 'CAD',
        paid_by_member_id: this.memberId(payer),
        expense_date: '2026-12-28',
        items: claims.map((_, i) => ({ description: `Dish ${i + 1}`, quantity: 1, amount_minor: 2000 })),
      },
    );
    for (const [i, names] of claims.entries()) {
      if (names.length === 0) continue;
      await this.api.call('PUT', `/expenses/${expense.id}/items/${items[i].id}/claims`, {
        member_ids: names.map((name) => this.memberId(name)),
      });
    }
  }

  async pay(expenseId: string, from: string, to: string, amountMinor: number): Promise<void> {
    await this.api.call('POST', `/groups/${this.id}/settlements`, {
      from_member_id: this.memberId(from),
      to_member_id: this.memberId(to),
      currency: 'CAD',
      amount_minor: amountMinor,
      payment_method: 'cash',
      expense_id: expenseId,
    });
  }
}

const table = (page: Page): Locator => page.getByRole('table', { name: 'Expenses' });
const row = (page: Page, title: string): Locator => table(page).getByRole('row').filter({ hasText: title });
/** The `Your share` cell is the row's last. */
const share = (page: Page, title: string): Locator => row(page, title).getByRole('cell').last();
const amount = (page: Page, title: string): Locator => share(page, title).locator('.et-share-val');
const label = (page: Page, title: string): Locator => share(page, title).locator('.et-share-label');
const breakdown = (page: Page, title: string) => share(page, title).locator('[title]').first().getAttribute('title');
const settleButton = (page: Page, title: string): Locator =>
  row(page, title).getByRole('button', { name: /^(Settle |Record settlement for )/ });

async function open(page: Page, title: string): Promise<void> {
  await page.goto('/');
  await expect(row(page, title)).toBeVisible();
}

const colour = (target: Locator) =>
  target.evaluate((el) => {
    const [r, g, b] = getComputedStyle(el).color.match(/\d+/g)!.map(Number);
    if (Math.max(r, g, b) - Math.min(r, g, b) < 60) return 'grey';
    if (r > g && r > b) return 'red';
    if (g > r) return 'green';
    return 'other';
  });

/** No row, and no hover title in the table, talks about owing. */
async function expectNoOwing(page: Page): Promise<void> {
  await expect(table(page)).not.toContainText(/\bowed?\b|unpaid/i);
  const titles = await table(page)
    .locator('[title]')
    .evaluateAll((all) => all.map((el) => el.getAttribute('title') ?? ''));
  expect(titles.length).toBeGreaterThan(0);
  expect(titles.filter((t) => /\bowed?\b|unpaid/i.test(t))).toEqual([]);
}

test('says who lent what, in colour, with the breakdown on hover', async ({ page, api }) => {
  const trip = await Trip.start(api, ['Jay', 'Eric']);
  await trip.add({ title: 'Dinner', shares: { Alex: 2420, Jay: 4840, Eric: 4840 } });
  await trip.add({ title: 'Gift', shares: { Alex: 0, Jay: 5000 } });
  await trip.add({ title: 'Massage', payer: 'Jay', shares: { Alex: 1200, Jay: 4800 } });
  await trip.add({ title: 'Museum', payer: 'Eric', shares: { Jay: 1000, Eric: 1000 } });
  await trip.add({ title: 'Souvenir', shares: { Alex: 950 } });
  await open(page, 'Dinner');

  await expect(table(page).getByRole('columnheader', { name: 'Your share' })).toBeVisible();

  await expect(amount(page, 'Dinner')).toHaveText('CA$96.80');
  await expect(label(page, 'Dinner')).toHaveText('You lent');
  expect(await colour(amount(page, 'Dinner'))).toBe('green');
  expect(await breakdown(page, 'Dinner')).toBe('You paid CA$121.00 · your share CA$24.20 · you lent CA$96.80');

  // Paid purely for a friend: everything is lent, and Alex's own part is nothing.
  await expect(amount(page, 'Gift')).toHaveText('CA$50.00');
  await expect(label(page, 'Gift')).toHaveText('You lent');
  expect(await colour(amount(page, 'Gift'))).toBe('green');
  expect(await breakdown(page, 'Gift')).toBe('You paid CA$50.00 · your share CA$0.00 · you lent CA$50.00');

  await expect(amount(page, 'Massage')).toHaveText('CA$12.00');
  await expect(label(page, 'Massage')).toHaveText('Jay lent');
  expect(await colour(amount(page, 'Massage'))).toBe('red');
  expect(await breakdown(page, 'Massage')).toBe('Jay paid CA$60.00 · Jay lent you CA$12.00');

  await expect(amount(page, 'Museum')).toHaveText('—');
  await expect(label(page, 'Museum')).toHaveCount(0);
  expect(await breakdown(page, 'Museum')).toBe('Eric paid CA$20.00 · you aren’t in this split');

  await expect(amount(page, 'Souvenir')).toHaveText('—');
  await expect(label(page, 'Souvenir')).toHaveText('Just you');
  expect(await breakdown(page, 'Souvenir')).toBe('You paid CA$9.50 · just you');

  // No sign: the colour and the label say which way the money went.
  await expect(share(page, 'Dinner')).not.toContainText(/[+−-]\s*CA/);
  await expect(share(page, 'Massage')).not.toContainText(/[+−-]\s*CA/);

  await expect(settleButton(page, 'Massage')).toHaveAttribute('title', 'Settle this expense (S)');
  await expect(settleButton(page, 'Dinner')).toHaveAttribute('title', 'Record settlement (S)');
  await expect(settleButton(page, 'Museum')).toHaveAttribute('title', 'Record settlement (S)');
  await expect(settleButton(page, 'Souvenir')).toHaveCount(0);

  await expectNoOwing(page);
});

test('uses full names when two people share a first name', async ({ page, api }) => {
  const trip = await Trip.start(api, ['Mai Nguyen', 'mai Tran', 'Eric Holm']);
  await trip.add({ title: 'Massage', payer: 'Mai Nguyen', shares: { Alex: 1200, 'Mai Nguyen': 4800 } });
  await trip.add({ title: 'Coffee', payer: 'Eric', shares: { Alex: 300, Eric: 300 } });
  await open(page, 'Massage');

  await expect(label(page, 'Massage')).toHaveText('Mai Nguyen lent');
  expect(await breakdown(page, 'Massage')).toBe('Mai Nguyen paid CA$60.00 · Mai Nguyen lent you CA$12.00');
  await expect(label(page, 'Coffee')).toHaveText('Eric lent');
});

test('marks what has been paid back, and only that', async ({ page, api }) => {
  const trip = await Trip.start(api, ['Jay', 'Eric', 'Mai']);
  const half = await trip.add({ title: 'Hotel', payer: 'Jay', shares: { Alex: 4000, Jay: 4000 } });
  const mine = await trip.add({ title: 'Coffee', payer: 'Jay', shares: { Alex: 365, Jay: 365 } });
  await trip.pay(half, 'Alex', 'Jay', 1000);
  await trip.pay(mine, 'Alex', 'Jay', 365);
  const all = await trip.add({ title: 'Tickets', shares: { Alex: 2000, Eric: 2000 } });
  const some = await trip.add({ title: 'Brunch', shares: { Alex: 2000, Eric: 2000, Mai: 2000 } });
  await trip.pay(all, 'Eric', 'Alex', 2000);
  await trip.pay(some, 'Eric', 'Alex', 2000);
  await open(page, 'Hotel');

  await expect(amount(page, 'Hotel')).toHaveText('CA$40.00');
  await expect(label(page, 'Hotel')).toHaveText('CA$10.00 paid');
  expect(await colour(amount(page, 'Hotel'))).toBe('red');
  expect(await colour(label(page, 'Hotel'))).toBe('green');

  await expect(amount(page, 'Coffee')).toHaveText('CA$3.65');
  await expect(label(page, 'Coffee')).toHaveText('Paid ✓');
  expect(await colour(amount(page, 'Coffee'))).toBe('grey');
  expect(await colour(label(page, 'Coffee'))).toBe('green');
  expect(await breakdown(page, 'Coffee')).toBe('Jay paid CA$7.30 · Jay lent you CA$3.65 · Paid ✓');

  await expect(amount(page, 'Tickets')).toHaveText('CA$20.00');
  await expect(label(page, 'Tickets')).toHaveText('Paid ✓');
  expect(await colour(amount(page, 'Tickets'))).toBe('grey');
  expect(await colour(label(page, 'Tickets'))).toBe('green');

  // One of two friends paid back: still lent, with the partial payment only in the breakdown.
  await expect(amount(page, 'Brunch')).toHaveText('CA$40.00');
  await expect(label(page, 'Brunch')).toHaveText('You lent');
  expect(await colour(amount(page, 'Brunch'))).toBe('green');
  expect(await breakdown(page, 'Brunch')).toBe(
    'You paid CA$60.00 · your share CA$20.00 · you lent CA$40.00 · CA$20.00 paid',
  );

  // The Split column keeps its own paid badge.
  for (const title of ['Coffee', 'Tickets', 'Brunch']) {
    await expect(row(page, title).getByRole('img', { name: /paid CA\$/ })).toHaveText('✓');
  }
  await expect(row(page, 'Hotel').getByRole('img', { name: /paid CA\$/ })).toHaveCount(0);

  await expectNoOwing(page);
});

test('says when items are still unclaimed', async ({ page, api }) => {
  const trip = await Trip.start(api, ['Mai', 'Eric']);
  await trip.addItemized('Night market', 'Alex', [[], []]);
  // Alex hasn't picked anything yet, which isn't the same as not being part of it.
  await trip.addItemized('Karaoke', 'Mai', [['Eric'], []]);
  await open(page, 'Night market');

  await expect(amount(page, 'Night market')).toHaveText('—');
  await expect(label(page, 'Night market')).toHaveText('Unclaimed');
  expect(await breakdown(page, 'Night market')).toBe('You paid CA$40.00 · CA$40.00 unclaimed');

  await expect(amount(page, 'Karaoke')).toHaveText('—');
  await expect(label(page, 'Karaoke')).toHaveText('Unclaimed');
  expect(await breakdown(page, 'Karaoke')).toBe('Mai paid CA$40.00 · CA$20.00 unclaimed');
  expect(await colour(label(page, 'Karaoke'))).not.toBe('grey');

  await expectNoOwing(page);

  const receipt = row(page, 'Night market');
  const pill = receipt.locator('.et-split-pill');
  const card = page.locator('.et-split-hover-card');
  await pill.hover();
  await expect(card).toBeVisible();
  await expect(pill).not.toHaveAttribute('title');
  const marker = receipt.getByRole('img', { name: '2 unclaimed items' });
  await expect(marker).toBeVisible();
  expect(await colour(marker)).toBe('red');
  await marker.hover();
  await expect(card).toHaveText('2 unclaimed items');
  await page.mouse.move(0, 0);
  await expect(card).toBeHidden();
  await marker.focus();
  await expect(card).toHaveText('2 unclaimed items');
  await page.keyboard.press('Tab');
  await expect(card).toBeHidden();
  await row(page, 'Karaoke').getByRole('img', { name: '1 unclaimed item' }).hover();
  await expect(card).toHaveText('1 unclaimed item');
  await receipt.hover();
  await receipt.getByRole('button', { name: 'Open details for Night market' }).click();
  const details = page.locator('aside.right-panel');
  for (const title of ['Dish 1', 'Dish 2']) {
    await details.locator('.ei-item').filter({ hasText: title }).getByRole('button', { name: 'All', exact: true }).click();
  }
  await expect(marker).toBeVisible();
  await details.locator('.claim-save-bar').getByRole('button', { name: 'Save', exact: true }).click();
  await expect(receipt.locator('.et-unclaimed-icon')).toBeHidden();
});

test('a long lender name gives way, but “lent” and the buttons never do', async ({ page, api }) => {
  const long = 'Christopher Montgomery-Featherstonehaugh';
  const trip = await Trip.start(api, [long, 'Christopher Lee']);
  await trip.add({ title: 'Long lender', payer: long, shares: { Alex: 20_900_000, [long]: 20_900_000 } });
  await open(page, 'Long lender');
  await page.evaluate(() => document.fonts.ready);

  const cell = share(page, 'Long lender');
  const name = cell.locator('.et-share-label-name');
  const suffix = cell.locator('.et-share-label-suffix');
  await expect(label(page, 'Long lender')).toHaveText(`${long} lent`);
  await expect(suffix).toHaveText('lent');
  expect(await name.evaluate((el) => el.scrollWidth > el.clientWidth)).toBe(true);
  expect(await suffix.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);

  await row(page, 'Long lender').hover();
  const settle = settleButton(page, 'Long lender');
  const details = row(page, 'Long lender').getByRole('button', { name: 'Open details for Long lender' });
  await expect(settle).toHaveCSS('opacity', '1');
  await expect(details).toHaveCSS('opacity', '1');
  // Let the 170ms glide finish before measuring.
  await expect
    .poll(() => settle.evaluate((el) => el.getBoundingClientRect().width))
    .toBeGreaterThanOrEqual(15);

  // The name gives way to the buttons; the amount, `lent` and the buttons all stay whole, inside the cell.
  const edge = (await cell.boundingBox())!;
  for (const target of [amount(page, 'Long lender'), suffix, settle, details]) {
    const box = (await target.boundingBox())!;
    expect(box.x).toBeGreaterThanOrEqual(edge.x - 0.5);
    expect(box.x + box.width).toBeLessThanOrEqual(edge.x + edge.width + 0.5);
  }
  for (const text of [amount(page, 'Long lender'), suffix]) {
    expect(await text.evaluate((el) => el.scrollWidth <= el.clientWidth)).toBe(true);
  }
  expect(await name.evaluate((el) => el.scrollWidth > el.clientWidth)).toBe(true);
  await expect(amount(page, 'Long lender')).toHaveText('CA$209,000.00');
});
