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

async function open(page: Page, title: string): Promise<void> {
  await page.goto('/');
  await expect(row(page, title)).toBeVisible();
}

/** No row, and no hover title in the table, talks about owing. */
async function expectNoOwing(page: Page): Promise<void> {
  await expect(table(page)).not.toContainText(/\bowed?\b|unpaid/i);
  const titles = await table(page)
    .locator('[title]')
    .evaluateAll((all) => all.map((el) => el.getAttribute('title') ?? ''));
  expect(titles.length).toBeGreaterThan(0);
  expect(titles.filter((t) => /\bowed?\b|unpaid/i.test(t))).toEqual([]);
}

test('shows lent, borrowed, paid and unclaimed states without owing language, and clears unclaimed after claiming', async ({
  page,
  api,
}) => {
  const trip = await Trip.start(api, ['Jay', 'Eric']);
  await trip.add({ title: 'Dinner', shares: { Alex: 2420, Jay: 4840, Eric: 4840 } });
  await trip.add({ title: 'Massage', payer: 'Jay', shares: { Alex: 1200, Jay: 4800 } });
  const coffee = await trip.add({ title: 'Coffee', payer: 'Jay', shares: { Alex: 365, Jay: 365 } });
  await trip.pay(coffee, 'Alex', 'Jay', 365);
  await trip.addItemized('Night market', 'Alex', [[], []]);
  await open(page, 'Dinner');

  await expect(table(page).getByRole('columnheader', { name: 'Your share' })).toBeVisible();

  await expect(amount(page, 'Dinner')).toHaveText('CA$96.80');
  await expect(label(page, 'Dinner')).toHaveText('You lent');

  await expect(amount(page, 'Massage')).toHaveText('CA$12.00');
  await expect(label(page, 'Massage')).toHaveText('Jay lent');

  await expect(amount(page, 'Coffee')).toHaveText('CA$3.65');
  await expect(label(page, 'Coffee')).toHaveText('Paid ✓');

  await expect(amount(page, 'Night market')).toHaveText('—');
  await expect(label(page, 'Night market')).toHaveText('Unclaimed');

  await expectNoOwing(page);

  // Hover card shows unclaimed count; claiming all items clears the unclaimed marker.
  const receipt = row(page, 'Night market');
  const card = page.locator('.et-split-hover-card');
  const marker = receipt.getByRole('img', { name: '2 unclaimed items' });
  await expect(marker).toBeVisible();
  await marker.hover();
  await expect(card).toHaveText('2 unclaimed items');
  await page.mouse.move(0, 0);
  await expect(card).toBeHidden();

  await receipt.hover();
  await receipt.getByRole('button', { name: 'Open details for Night market' }).click();
  const details = page.locator('aside.right-panel');
  for (const dish of ['Dish 1', 'Dish 2']) {
    await details.locator('.ei-item').filter({ hasText: dish }).getByRole('button', { name: 'All', exact: true }).click();
  }
  await expect(marker).toBeVisible();
  await details.locator('.claim-save-bar').getByRole('button', { name: 'Save', exact: true }).click();
  await expect(receipt.locator('.et-unclaimed-icon')).toBeHidden();
});
