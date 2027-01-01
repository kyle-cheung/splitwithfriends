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

test('shows lent, borrowed, paid and unclaimed rows without owing language, and opens the sheet by tap or key', async ({
  page,
  api,
}) => {
  const trip = await Trip.start(api, ['Mai Nguyen', 'Eric']);
  await trip.add({ title: 'Dinner', shares: { Alex: 2420, Mai: 4840, Eric: 4840 } });
  await trip.add({ title: 'Massage', payer: 'Mai', currency: 'USD', shares: { Alex: 1200, Mai: 4800 } });
  const coffee = await trip.add({ title: 'Coffee', payer: 'Mai', shares: { Alex: 365, Mai: 365 } });
  await trip.pay(coffee, 'Alex', 'Mai', 365);
  await trip.addItemized('Night market', 'Alex', [[], []]);
  await open(page, 'Dinner');

  await expect(row(page, 'Dinner')).toContainText('You lent CA$96.80');
  await expect(row(page, 'Massage')).toContainText('Mai lent you $12.00');
  await expect(row(page, 'Coffee')).toContainText('Mai lent you CA$3.65 ✓ Paid');
  await expect(row(page, 'Night market').getByText('Some items unclaimed')).toHaveCount(1);

  // Non-negotiable: expense rows never show "owe" or "unpaid".
  await expect(page.getByRole('list', { name: 'Expenses' })).not.toContainText(/\bowed?\b|unpaid/i);

  const detail = sheet(page, 'Expense details');
  const close = async () => {
    await detail.getByRole('button', { name: 'Expenses' }).click();
    await expect(detail).toBeHidden();
  };
  await row(page, 'Dinner').click();
  await expect(detail.getByRole('heading', { name: 'Dinner' })).toBeVisible();
  await close();
  for (const key of ['Enter', 'Space']) {
    await row(page, 'Dinner').press(key);
    await expect(detail).toBeVisible();
    await close();
  }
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
    // Every piece of text with a digit in it stays inside the row and uncovered.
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
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBe(360);
  });
});
