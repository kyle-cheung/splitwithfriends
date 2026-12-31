import type { Page, Request } from '@playwright/test';
import {
  type Api,
  composer,
  expect,
  expectBackLeaves,
  fakeViewport,
  historyDepth,
  openApp,
  openComposer,
  test,
} from './fixtures';

/** The phone composer: what fits, what it remembers, and what it sends. */

const LONG_NAME = 'Christopher Montgomery-Featherstonehaugh the Third';
const FIVE = ['Jay', 'Eric', 'Mai', LONG_NAME];
const TWELVE = [...FIVE, 'Ana', 'Bo', 'Cy', 'Di', 'Ed', 'Flo', 'Gus'];

const shares = (page: Page) => page.getByRole('dialog', { name: /^Split/ });
const title = (page: Page) => page.getByLabel('Description');
const amount = (page: Page) => page.getByLabel('Amount', { exact: true });
const add = (page: Page) => page.getByRole('button', { name: 'Add expense' });
const payer = (page: Page) => page.getByRole('button', { name: /^Paid by/ });
const split = (page: Page) => page.getByRole('button', { name: /^Split:/ });
const share = (page: Page, name: string) => page.getByLabel(`share for ${name}`);
const settled = (page: Page) => composer(page).getByLabel('Settled amount in CAD');

interface GroupOptions {
  splitType?: 'equal' | 'exact' | 'percentage';
  currency?: string;
  friends?: string[];
}

async function start(page: Page, api: Api, options: GroupOptions = {}): Promise<void> {
  const { splitType = 'equal', currency = 'CAD', friends = FIVE } = options;
  await api.register();
  const created = await api.call<{ id?: string; group?: { id: string } }>('POST', '/groups', {
    name: 'Hanoi',
    default_currency: currency,
    available_currencies: [...new Set([currency, 'CAD', 'USD'])],
    default_split_type: splitType,
    initial_members: friends,
  });
  const id = (created.group?.id ?? created.id)!;
  const list = await api.call<{ members: { id: string; display_name: string }[] }>('GET', `/groups/${id}/members`);
  await api.addExpense({ id, name: 'Hanoi', members: list.members }, 'Airport taxi', 2400);
  await openApp(page);
  await openComposer(page);
  await expect(title(page)).toBeFocused();
}

/** Adds the expense and returns what was sent. */
async function submitted(page: Page, submit: () => Promise<void>) {
  const isCreate = (r: Request) => r.method() === 'POST' && /\/expenses$/.test(r.url());
  const [request] = await Promise.all([page.waitForRequest(isCreate), submit()]);
  await expect(composer(page)).toBeHidden();
  return request.postDataJSON() as {
    split_type: string;
    split_scope: string;
    paid_by_member_id: string;
    settle_currency: string;
    settle_amount_minor: number;
    splits: { member_id: string; share_minor: number }[];
  };
}

const total = (splits: { share_minor: number }[]) => splits.reduce((sum, s) => sum + s.share_minor, 0);

async function chooseCurrency(page: Page, code: string): Promise<void> {
  await page.getByLabel(/^Expense currency/).locator('visible=true').click();
  await page.getByRole('option', { name: code }).click();
}

test('title, amount, Enter adds an equal split', async ({ page, api }) => {
  await start(page, api);
  await page.keyboard.type('Dinner');
  await page.keyboard.press('Enter');
  await expect(amount(page)).toBeFocused();
  await page.keyboard.type('84.51');
  const sent = await submitted(page, () => page.keyboard.press('Enter'));
  expect(sent).toMatchObject({ split_type: 'equal', split_scope: 'all_group' });
  expect(sent.splits).toHaveLength(5);
  expect(total(sent.splits)).toBe(8451);
});

test('everything through Add fits in the 345px above the keyboard', async ({ page, api }) => {
  await page.setViewportSize({ width: 393, height: 660 });
  await fakeViewport.install(page);
  await start(page, api, { friends: TWELVE });
  await title(page).fill('Taxi');
  await chooseCurrency(page, 'USD');
  await payer(page).click();
  await composer(page).getByRole('button', { name: LONG_NAME }).last().click();
  await composer(page).getByRole('button', { name: /Settle in CAD/ }).click();
  await settled(page).fill('1.234');
  await amount(page).fill('50.123');
  await fakeViewport.set(page, { height: 345 });

  const box = await composer(page).evaluate((el) => {
    const body = el.querySelector('[data-sheet-body]')!;
    const button = el.querySelector('[data-demo="qa-submit"]')!;
    return {
      top: el.getBoundingClientRect().top,
      addBottom: button.getBoundingClientRect().bottom,
      scrolls: body.scrollHeight > body.clientHeight,
      sideways: el.scrollWidth > el.clientWidth,
    };
  });
  expect(box.top).toBeGreaterThanOrEqual(0);
  expect(box.addBottom).toBeLessThanOrEqual(345);
  expect(box).toMatchObject({ scrolls: false, sideways: false });

  // Exact has no room for twelve people here, but Done stays in reach
  await split(page).click();
  await page.getByRole('button', { name: 'Exact', exact: true }).click();
  const done = (await page.getByRole('button', { name: 'Done' }).boundingBox())!;
  expect(done.y + done.height).toBeLessThanOrEqual(345);
});

test('controls are at least 44px and text at least 16px', async ({ page, api }) => {
  await start(page, api, { friends: TWELVE });
  await amount(page).fill('50');
  const tooSmall = () =>
    page.getByRole('dialog').evaluate((el) =>
      [...el.querySelectorAll('button, input')].flatMap((control) => {
        // 43.9: a sheet still sliding can measure 43.99997.
        const { width, height } = (control.closest('label') ?? control).getBoundingClientRect();
        const text = control.tagName === 'INPUT' ? parseFloat(getComputedStyle(control).fontSize) : 16;
        return width < 43.9 || height < 43.9 || text < 16 ? [`${control.className} ${width}x${height} ${text}px`] : [];
      }),
    );
  expect(await tooSmall()).toEqual([]);
  await expect(amount(page)).toHaveCSS('font-size', '25px');
  await payer(page).click();
  expect(await tooSmall()).toEqual([]);
  await split(page).click();
  expect(await tooSmall()).toEqual([]);
  await page.getByRole('button', { name: 'Percentage' }).click();
  await expect(share(page, 'Jay')).toHaveValue(/^8\.3/);
  expect(await tooSmall()).toEqual([]);
});

test('payer and split choices take focus from the keyboard and close again', async ({ page, api }) => {
  await start(page, api);
  await payer(page).click();
  await expect(title(page)).not.toBeFocused();
  await composer(page).getByRole('button', { name: 'Jay' }).click();
  await expect(payer(page)).toHaveText('Jay');
  await expect(composer(page).getByRole('button', { name: 'Eric' })).toBeHidden();

  await split(page).click();
  await page.getByRole('checkbox', { name: 'Eric' }).click();
  await expect(split(page)).toHaveText('Equally, 4 of 5');
  await title(page).click();
  await expect(page.getByRole('checkbox', { name: 'Eric' })).toBeHidden();
});

test('closing keeps the whole draft, split included; adding clears it', async ({ page, api }) => {
  await start(page, api);
  await title(page).fill('Bia hoi');
  await amount(page).fill('40');
  await split(page).click();
  await page.getByRole('checkbox', { name: 'Eric' }).click();
  await page.getByRole('button', { name: 'Close', exact: true }).click();
  await expect(composer(page)).toBeHidden();

  await openComposer(page);
  await expect(title(page)).toHaveValue('Bia hoi');
  await expect(split(page)).toHaveText('Equally, 4 of 5');
  const sent = await submitted(page, () => add(page).click());
  expect(sent.split_scope).toBe('selected_members');
  expect(sent.splits.map((s) => s.share_minor)).toEqual([1000, 1000, 1000, 1000]);

  await openComposer(page);
  await expect(title(page)).toHaveValue('');
  await expect(split(page)).toHaveText('Equally');
});

test('untouched exact shares follow the amount; edited ones stay put', async ({ page, api }) => {
  await start(page, api, { splitType: 'exact' });
  await title(page).fill('Groceries');
  await amount(page).fill('100');
  await expect(split(page)).toHaveText('Exact');
  await amount(page).fill('84.50');
  await expect(add(page)).toBeEnabled();

  await split(page).click();
  await expect(shares(page).getByRole('heading')).toHaveText('Split CA$84.50');
  await expect(share(page, 'Jay')).toHaveValue('16.90');
  await share(page, 'Jay').fill('10');
  await expect(page.getByRole('status').filter({ hasText: 'CA$6.90 left' })).toBeVisible();
  await page.getByRole('button', { name: 'Done' }).click();
  await expect(split(page)).toHaveText('CA$6.90 left');
  await expect(add(page)).toBeDisabled();

  await amount(page).fill('100');
  await expect(split(page)).toHaveText('CA$22.40 left');
  await page.getByRole('button', { name: 'Close', exact: true }).click();
  await expect(composer(page)).toBeHidden();
  await openComposer(page);
  await split(page).click();
  await expect(share(page, 'Jay')).toHaveValue('10');
  await page.getByRole('button', { name: 'Split the rest' }).click();
  await page.getByRole('button', { name: 'Done' }).click();
  const sent = await submitted(page, () => add(page).click());
  expect(sent.split_type).toBe('exact');
  expect(total(sent.splits)).toBe(10000);
});

test('"Split the rest" adds to typed percentages, and a comma works as a decimal point', async ({ page, api }) => {
  await start(page, api, { splitType: 'percentage', friends: ['Jay', 'Eric'] });
  await title(page).fill('Groceries');
  await amount(page).fill('100');
  await split(page).click();
  await share(page, 'Jay').fill('60');
  await share(page, 'Eric').fill('20');
  await share(page, 'Alex Tester').fill('9,5');
  await expect(page.getByRole('status').filter({ hasText: '10.5% left' })).toBeVisible();
  await page.getByRole('button', { name: 'Split the rest' }).click();
  await expect(share(page, 'Jay')).toHaveValue('63.5');
  await expect(share(page, 'Eric')).toHaveValue('23.5');
  await expect(share(page, 'Alex Tester')).toHaveValue('13');
});

for (const [currency, typed, minor] of [
  ['VND', '1850003', 1850003],
  ['JPY', '1001', 1001],
] as const) {
  test(`fills exact shares with whole ${currency}`, async ({ page, api }) => {
    await start(page, api, { splitType: 'exact', currency });
    await title(page).fill('Pho');
    await amount(page).fill(typed);
    await split(page).click();
    await expect(share(page, 'Jay')).toHaveValue(/^\d+$/);
    await page.getByRole('checkbox', { name: 'Eric' }).click();
    await page.getByRole('button', { name: 'Done' }).click();
    const sent = await submitted(page, () => add(page).click());
    expect(sent.splits).toHaveLength(4);
    expect(total(sent.splits)).toBe(minor);
  });
}

test('closing with Back keeps the split', async ({ page, api }) => {
  await start(page, api);
  await amount(page).fill('40');
  await split(page).click();
  await page.getByRole('checkbox', { name: 'Eric' }).click();
  await page.goBack();
  await expect(composer(page)).toBeHidden();
  await openComposer(page);
  await expect(split(page)).toHaveText('Equally, 4 of 5');

  await split(page).click();
  await page.getByRole('button', { name: 'Exact', exact: true }).click();
  await share(page, 'Jay').fill('25');
  await page.goBack();
  await expect(split(page)).toHaveText('CA$15.00 over');
  await page.goBack();
  await expect(composer(page)).toBeHidden();
  await openComposer(page);
  await split(page).click();
  await expect(share(page, 'Jay')).toHaveValue('25');
  await expect(page.getByRole('checkbox', { name: 'Eric' })).not.toBeChecked();
});

test('nothing can be changed while saving, and a failed save keeps everything', async ({ page, api }) => {
  await start(page, api);
  let respond = () => {};
  const held = new Promise<void>((resolve) => (respond = resolve));
  await page.route('**/api/v1/groups/*/expenses', async (route) => {
    if (route.request().method() !== 'POST') return route.continue();
    await held;
    await route.fulfill({ status: 500, json: { error: { code: 'INTERNAL', message: 'Try again' } } });
  });
  await title(page).fill('Dinner');
  await amount(page).fill('50');
  await payer(page).click();
  await composer(page).getByRole('button', { name: 'Jay' }).click();
  await split(page).click();
  await page.getByRole('checkbox', { name: 'Eric' }).click();
  await add(page).click();
  await expect(composer(page).getByRole('button', { name: 'Adding...' })).toBeVisible();

  await page.keyboard.type('lost words');
  for (const control of ['[data-demo="qa-title"]', '[data-demo="qa-payer"]', '.cc-chip-split', '.mcr-toggle']) {
    await composer(page).locator(control).first().click({ force: true });
    await page.keyboard.type('x');
  }
  // Items hands the draft to the receipt screen, which would close the sheet mid-save
  await composer(page).locator('.smt-btn').last().click({ force: true });
  await expect(composer(page)).toBeVisible();

  respond();
  await expect(add(page)).toBeEnabled();
  await expect(title(page)).toHaveValue('Dinner');
  await expect(amount(page)).toHaveValue('50');
  await expect(payer(page)).toHaveText('Jay');
  await expect(split(page)).toHaveText('Equally, 4 of 5');
  await title(page).fill('Dinner again');
  await expect(title(page)).toHaveValue('Dinner again');
});

test('Back leaves the Exact view, then the sheet, then the app', async ({ page, api }) => {
  await start(page, api);
  await amount(page).fill('50');
  await split(page).click();
  await page.getByRole('button', { name: 'Exact', exact: true }).click();
  await share(page, 'Jay').fill('30');
  await page.goBack();
  await expect(composer(page)).toBeVisible();
  await expect(split(page)).toHaveText('CA$20.00 over');
  await page.goBack();
  await expect(composer(page)).toBeHidden();
  await page.waitForTimeout(200);
  await expectBackLeaves(page, '/privacy');
});

test.describe('Items', () => {
  const items = (page: Page) => page.getByRole('dialog', { name: 'Add items' });
  const backToSplit = (page: Page) => items(page).getByRole('button', { name: 'Back to split' });
  // In Exact the sheet is named after the split, so find Items in whichever sheet is up
  const itemsTab = (page: Page) => page.getByRole('dialog').getByRole('button', { name: 'Items', exact: true });

  async function openItems(page: Page, mode: 'Equal' | 'Exact'): Promise<void> {
    await title(page).fill('Dinner');
    await amount(page).fill('50');
    await split(page).click();
    if (mode === 'Exact') await page.getByRole('button', { name: 'Exact', exact: true }).click();
    await itemsTab(page).click();
    await expect(items(page)).toBeVisible();
    await expect(composer(page)).toBeHidden();
  }

  test('asks only for what the expense still needs', async ({ page, api }) => {
    await start(page, api);
    await openItems(page, 'Equal');
    await items(page).getByRole('tab', { name: 'Enter manually' }).click();
    // The group is the one the expense was started in
    await expect(items(page).getByLabel('Destination group')).toHaveCount(0);
    // The code alone, not the code and the symbol
    await expect(items(page).getByLabel('Receipt currency')).toHaveText('CAD', { useInnerText: true });
  });

  test('Back returns to the split it was opened from, draft intact', async ({ page, api }) => {
    await start(page, api);
    await openItems(page, 'Exact');
    await backToSplit(page).click();
    await expect(items(page)).toBeHidden();
    await expect(shares(page)).toBeVisible();
    await page.getByRole('button', { name: 'Back to expense' }).click();
    await expect(title(page)).toHaveValue('Dinner');
    await expect(amount(page)).toHaveValue('50');

    await split(page).click();
    await itemsTab(page).click();
    await expect(items(page)).toBeVisible();
    // The sheet and its Split view gave up their two entries; Items keeps one
    await historyDepth(page, 1);
    await page.goBack();
    await expect(items(page)).toBeHidden();
    await expect(shares(page)).toBeVisible();
    await page.goBack();
    await expect(composer(page)).toBeVisible();
    await page.goBack();
    await expect(composer(page)).toBeHidden();
    await page.waitForTimeout(200);
    await expectBackLeaves(page, '/privacy');
  });

  test('Back from an equal split reopens its choices', async ({ page, api }) => {
    await start(page, api);
    await openItems(page, 'Equal');
    await backToSplit(page).click();
    await expect(composer(page)).toBeVisible();
    await expect(itemsTab(page)).toBeVisible();
  });

  test('Back asks before dropping typed items; X closes everything', async ({ page, api }) => {
    await start(page, api);
    await openItems(page, 'Equal');
    await items(page).getByRole('tab', { name: 'Enter manually' }).click();
    await items(page).getByLabel('Item 1 description').fill('Ramen');
    await backToSplit(page).click();
    const prompt = page.getByRole('alertdialog');
    await expect(prompt).toBeVisible();
    await prompt.getByRole('button', { name: 'Keep editing' }).click();
    await expect(items(page).getByLabel('Item 1 description')).toHaveValue('Ramen');
    await backToSplit(page).click();
    await prompt.getByRole('button', { name: /discard/i }).click();
    await expect(items(page)).toBeHidden();
    await expect(composer(page)).toBeVisible();

    await itemsTab(page).click();
    await items(page).getByRole('button', { name: 'Close' }).click();
    await expect(items(page)).toBeHidden();
    await page.waitForTimeout(300);
    await expect(composer(page)).toBeHidden();
  });

  test('the Scan button has no Back: nothing was open before it', async ({ page, group }) => {
    expect(group.id).toBeTruthy();
    await openApp(page);
    await page.getByRole('group', { name: 'Group actions' }).getByRole('button', { name: 'Scan receipt' }).click();
    await expect(items(page)).toBeVisible();
    await expect(backToSplit(page)).toHaveCount(0);
  });
});

test('X in the Exact view closes the sheet and leaves no history behind', async ({ page, api }) => {
  await start(page, api, { splitType: 'exact' });
  await split(page).click();
  await expect(shares(page)).toBeVisible();
  await page.getByRole('button', { name: 'Close', exact: true }).click();
  await expect(shares(page)).toBeHidden();
  await page.waitForTimeout(400);
  await expectBackLeaves(page, '/privacy');
});

test('Enter in a share moves on and never adds the expense', async ({ page, api }) => {
  await start(page, api, { splitType: 'exact', friends: ['Jay'] });
  await title(page).fill('Coffee');
  await amount(page).fill('10');
  await split(page).click();
  const inputs = page.getByLabel(/share for/);
  await inputs.first().press('Enter');
  await expect(inputs.last()).toBeFocused();
  await inputs.last().press('Enter');
  await expect(composer(page)).toBeVisible();
  await expect(split(page)).toBeFocused();
});

test('a foreign expense can be settled in the group currency from one row', async ({ page, api }) => {
  await start(page, api);
  await title(page).fill('Taxi');
  await chooseCurrency(page, 'USD');
  await amount(page).fill('24');
  await composer(page).getByRole('button', { name: /Settle in CAD/ }).click();
  await expect(settled(page)).toBeFocused();
  await settled(page).fill('32.89');
  const sent = await submitted(page, () => add(page).click());
  expect(sent).toMatchObject({ settle_currency: 'CAD', settle_amount_minor: 3289 });
  expect(total(sent.splits)).toBe(3289);
});
