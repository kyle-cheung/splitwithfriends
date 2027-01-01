import type { Locator, Page } from '@playwright/test';
import { expect, sheet, test, type Api, type Member } from './fixtures';

/** The phone list row: who paid, what it cost, and one sentence about what it means for the viewer, who is Alex. */

interface Row {
  title: string;
  payer?: string;
  currency?: string;
  /** Minor units by member name. The total is their sum. */
  shares: Record<string, number>;
}

class Trip {
  private constructor(
    private api: Api,
    private id: string,
    private members: Member[],
  ) {}

  static async start(api: Api, friends = ['Mai', 'Eric']): Promise<Trip> {
    await api.register();
    const created = await api.call<{ id?: string; group?: { id: string } }>('POST', '/groups', {
      name: 'Hanoi',
      default_currency: 'CAD',
      available_currencies: ['CAD', 'USD', 'VND'],
      initial_members: friends,
    });
    const id = (created.group?.id ?? created.id)!;
    const { members } = await api.call<{ members: Member[] }>('GET', `/groups/${id}/members`);
    return new Trip(api, id, members);
  }

  private memberId(name: string): string {
    return this.members.find((m) => m.display_name.startsWith(name))!.id;
  }

  async add({ title, payer = 'Alex', currency = 'CAD', shares }: Row): Promise<string> {
    const entries = Object.entries(shares);
    const { id } = await this.api.call<{ id: string }>('POST', `/groups/${this.id}/expenses`, {
      title,
      paid_currency: currency,
      paid_amount_minor: entries.reduce((sum, [, minor]) => sum + minor, 0),
      settle_currency: currency,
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

const row = (page: Page, title: string): Locator =>
  page.getByRole('list', { name: 'Expenses' }).getByRole('button').filter({ hasText: title });

async function open(page: Page, title: string): Promise<void> {
  await page.goto('/');
  await expect(row(page, title)).toBeVisible();
}

const colour = (target: Locator) =>
  target.evaluate((el) => {
    const [r, g, b] = getComputedStyle(el).color.match(/\d+/g)!.map(Number);
    if (Math.max(r, g, b) - Math.min(r, g, b) < 60) return 'grey';
    return r > g ? 'red' : 'green';
  });

test('says who lent what, with the payer, the total and the date', async ({ page, api }) => {
  const trip = await Trip.start(api, ['Mai Nguyen', 'Eric']);
  await trip.add({ title: 'Dinner', shares: { Alex: 2420, Mai: 4840, Eric: 4840 } });
  await trip.add({ title: 'Massage', payer: 'Mai', currency: 'USD', shares: { Alex: 1200, Mai: 4800 } });
  await trip.add({ title: 'Museum', payer: 'Eric', shares: { Mai: 1000, Eric: 1000 } });
  await trip.add({ title: 'Souvenir', shares: { Alex: 950 } });
  await trip.add({ title: 'Parking', payer: 'Eric', shares: { Alex: 0, Eric: 800 } });
  await open(page, 'Dinner');

  await expect(row(page, 'Dinner')).toContainText('You lent CA$96.80');
  await expect(row(page, 'Dinner')).toContainText('CA$121.00');
  await expect(row(page, 'Dinner')).toContainText('Dec 28');
  await expect(row(page, 'Dinner').getByRole('img', { name: 'Paid by you' })).toHaveText('AT');
  expect(await colour(row(page, 'Dinner').getByText('CA$96.80'))).toBe('green');

  await expect(row(page, 'Massage')).toContainText('Mai lent you $12.00');
  await expect(row(page, 'Massage')).toContainText('$60.00');
  await expect(row(page, 'Massage').getByRole('img', { name: 'Paid by Mai Nguyen' })).toHaveText('MN');
  expect(await colour(row(page, 'Massage').getByText('$12.00'))).toBe('red');

  await expect(row(page, 'Museum')).toContainText('You weren’t in this split');
  await expect(row(page, 'Souvenir')).toContainText('You paid for yourself');
  await expect(row(page, 'Parking')).toContainText('Your part was CA$0.00');
  expect(await colour(row(page, 'Parking').getByText('CA$0.00'))).toBe('grey');

  await expect(
    page.getByRole('button', { name: 'Massage $60.00 Mai lent you $12.00 Dec 28 Paid by Mai Nguyen', exact: true }),
  ).toBeVisible();
  // Balances live in the balances panel, and the rest is inside the expense.
  await expect(page.getByRole('list', { name: 'Expenses' })).not.toContainText(/\bowe|unpaid|your share|settle|Paid by|[#=%]/i);
});

test('uses full names when two people share a first name', async ({ page, api }) => {
  const trip = await Trip.start(api, ['Mai Nguyen', 'mai Tran', 'Eric Holm']);
  await trip.add({ title: 'Massage', payer: 'Mai Nguyen', shares: { Alex: 1200, Mai: 4800 } });
  await trip.add({ title: 'Coffee', payer: 'Eric', shares: { Alex: 300, Eric: 300 } });
  await open(page, 'Massage');
  await expect(row(page, 'Massage')).toContainText('Mai Nguyen lent you CA$12.00');
  await expect(row(page, 'Coffee')).toContainText(/(?<!Holm )Eric lent you CA\$3\.00/);
});

test('marks what has been paid back, and only that', async ({ page, api }) => {
  const trip = await Trip.start(api);
  const half = await trip.add({ title: 'Hotel', payer: 'Mai', shares: { Alex: 4000, Mai: 4000 } });
  const mine = await trip.add({ title: 'Coffee', payer: 'Mai', shares: { Alex: 365, Mai: 365 } });
  await trip.pay(half, 'Alex', 'Mai', 1000);
  await trip.pay(mine, 'Alex', 'Mai', 365);
  const all = await trip.add({ title: 'Tickets', shares: { Alex: 2000, Eric: 2000 } });
  const some = await trip.add({ title: 'Dinner', shares: { Alex: 2000, Eric: 2000, Mai: 2000 } });
  await trip.pay(all, 'Eric', 'Alex', 2000);
  await trip.pay(some, 'Eric', 'Alex', 2000);
  await open(page, 'Hotel');

  await expect(row(page, 'Hotel')).toContainText('Mai lent you CA$40.00 CA$10.00 paid');
  expect(await colour(row(page, 'Hotel').getByText('CA$40.00', { exact: true }))).toBe('red');
  await expect(row(page, 'Coffee')).toContainText('Mai lent you CA$3.65 ✓ Paid');
  expect(await colour(row(page, 'Coffee').getByText('CA$3.65'))).toBe('grey');
  await expect(row(page, 'Tickets')).toContainText('You lent CA$20.00 ✓ Paid');
  expect(await colour(row(page, 'Tickets').getByText('CA$20.00'))).toBe('grey');
  await expect(row(page, 'Dinner')).toContainText('You lent CA$40.00');
  await expect(row(page, 'Dinner')).not.toContainText(/paid/i);
});

test('mentions unclaimed items once', async ({ page, api }) => {
  const trip = await Trip.start(api);
  await trip.addItemized('Night market', 'Alex', [[], []]);
  await trip.addItemized('Hot pot', 'Alex', [['Mai'], []]);
  await trip.addItemized('Seafood', 'Mai', [['Alex'], []]);
  await trip.addItemized('Brunch', 'Alex', [['Mai'], ['Eric']]);
  // Alex hasn't picked anything yet, which isn't the same as not being part of it.
  await trip.addItemized('Karaoke', 'Mai', [['Eric'], []]);
  await trip.addItemized('Bus', 'Mai', [['Eric'], ['Mai']]);
  await open(page, 'Night market');

  const unclaimed = (title: string) => row(page, title).getByText('Some items unclaimed');
  await expect(unclaimed('Night market')).toHaveCount(1);
  await expect(row(page, 'Night market')).not.toContainText('You');
  await expect(row(page, 'Hot pot')).toContainText('You lent CA$20.00');
  await expect(unclaimed('Hot pot')).toHaveCount(1);
  await expect(row(page, 'Seafood')).toContainText('Mai lent you CA$20.00');
  await expect(unclaimed('Seafood')).toHaveCount(1);
  await expect(row(page, 'Brunch')).toContainText('You lent CA$40.00');
  await expect(unclaimed('Karaoke')).toHaveCount(1);
  await expect(row(page, 'Karaoke')).not.toContainText('You');
  await expect(row(page, 'Bus')).toContainText('You weren’t in this split');
  await expect(unclaimed('Brunch')).toHaveCount(0);
});

test("falls back to who paid when the viewer's seat isn't known", async ({ page, api }) => {
  const trip = await Trip.start(api);
  await trip.add({ title: 'Massage', payer: 'Mai', shares: { Alex: 1200, Mai: 4800 } });
  // Hide every member's account from the group screen's snapshot, so the viewer's seat can't be found.
  await page.route(/\/api\/v1\/groups\/[^/]+\/snapshot$/, async (route) => {
    const response = await route.fetch();
    const json = await response.json();
    const anonymous = (members: { user_id: string | null }[]) => members.map((m) => ({ ...m, user_id: null }));
    json.members = anonymous(json.members);
    if (Array.isArray(json.group.members)) json.group = { ...json.group, members: anonymous(json.group.members) };
    await route.fulfill({ response, json });
  });
  await open(page, 'Massage');
  await expect(row(page, 'Massage')).toContainText('CA$60.00 Paid by Mai Dec 28');
  await expect(row(page, 'Massage')).not.toContainText('lent');
});

test.describe('on a narrow phone', () => {
  test.use({ viewport: { width: 360, height: 660 } });

  test('names and titles give way, amounts never do', async ({ page, api }) => {
    const trip = await Trip.start(api, ['Christopher Montgomery-Featherstonehaugh', 'Christopher Lee', 'Mai']);
    const title = 'Train to Sapa, two sleeper cabins and breakfast';
    const long = 'Christopher Montgomery';
    const paid = await trip.add({ title, payer: long, shares: { Alex: 45_000_000, [long]: 100 } });
    await trip.pay(paid, 'Alex', long, 45_000_000);
    const partly = await trip.add({ title: 'Villa', payer: long, shares: { Alex: 45_000_000, [long]: 100 } });
    await trip.pay(partly, 'Alex', long, 44_999_999);
    await trip.add({ title: 'Hotel', payer: 'Mai', currency: 'VND', shares: { Alex: 12_850_000, Mai: 1 } });
    await trip.add({ title: 'Island', shares: { Mai: 1_000_000_000_000_000 } });
    await open(page, title);
    await page.evaluate(() => document.fonts.ready);

    const rows = page.getByRole('list', { name: 'Expenses' }).getByRole('button');
    await expect(rows).toHaveCount(4);
    // Every piece of text with a digit in it: is all of it inside the row, and not covered by a neighbour?
    const clipped = await rows.evaluateAll((all) =>
      all.flatMap((el) => {
        const walker = document.createTreeWalker(el, NodeFilter.SHOW_TEXT);
        const boxes: { text: string; box: DOMRect; seen: DOMRect; parent: Element }[] = [];
        while (walker.nextNode()) {
          const text = walker.currentNode.textContent!.trim();
          if (!text) continue;
          const range = document.createRange();
          range.selectNodeContents(walker.currentNode);
          const parent = walker.currentNode.parentElement!;
          boxes.push({ text, box: range.getBoundingClientRect(), seen: parent.getBoundingClientRect(), parent });
        }
        const edge = el.getBoundingClientRect();
        const cut = boxes.filter(
          ({ text, box, seen }) =>
            /\d/.test(text) && (box.right > seen.right + 1 || box.left < edge.left + 8 || box.right > edge.right - 8),
        );
        const overlaps = boxes.filter(({ seen: a, parent }, i) =>
          boxes.some(
            ({ seen: b, parent: other }, j) =>
              i < j && !parent.contains(other) && !other.contains(parent) &&
              a.left < b.right - 1 && b.left < a.right - 1 && a.top < b.bottom - 1 && b.top < a.bottom - 1,
          ),
        );
        return [...cut, ...overlaps].map(({ text }) => text);
      }),
    );
    expect(clipped).toEqual([]);

    const paidRow = rows.filter({ hasText: title });
    const isCut = (target: Locator) => target.evaluate((el) => el.scrollWidth > el.clientWidth);
    expect(await isCut(paidRow.getByText(title))).toBe(true);
    expect(await isCut(paidRow.getByText(/^Christopher Montgomery/))).toBe(true);
    // The name shrinks before the row grows.
    const [amount, mark] = [paidRow.getByText('CA$450,000.00', { exact: true }), paidRow.getByText('✓ Paid')];
    expect(Math.abs((await amount.boundingBox())!.y - (await mark.boundingBox())!.y)).toBeLessThan(6);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(360);
  });
});

test('the whole row opens the expense, by tap or by key', async ({ page, api }) => {
  const trip = await Trip.start(api);
  await trip.add({ title: 'Dinner', shares: { Alex: 2420, Mai: 4840 } });
  await open(page, 'Dinner');
  const detail = sheet(page, 'Expense details');
  const box = (await row(page, 'Dinner').boundingBox())!;
  expect(box.height).toBeGreaterThanOrEqual(52);

  const close = async () => {
    await detail.getByRole('button', { name: 'Expenses' }).click();
    await expect(detail).toBeHidden();
  };
  for (const position of [
    { x: 3, y: 3 },
    { x: box.width - 3, y: box.height - 3 },
  ]) {
    await row(page, 'Dinner').click({ position });
    await expect(detail.getByRole('heading', { name: 'Dinner' })).toBeVisible();
    await close();
  }
  for (const key of ['Enter', 'Space']) {
    await row(page, 'Dinner').press(key);
    await expect(detail).toBeVisible();
    await close();
  }
});
