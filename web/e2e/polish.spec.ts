import type { Locator, Page } from '@playwright/test';
import { Api, expect, openApp, sheet, test, type SeededGroup } from './fixtures';

/** Small layout and copy faults that only show with real data: long symbols, long emails, a guest's first claim. */

const desktop = { viewport: { width: 1280, height: 800 }, isMobile: false, hasTouch: false };

async function addDinner(api: Api, group: SeededGroup, currency: string): Promise<string> {
  const { expense } = await api.call<{ expense: { id: string } }>('POST', `/groups/${group.id}/expenses/itemized`, {
    title: 'Night market',
    paid_currency: currency,
    settle_currency: currency,
    paid_by_member_id: group.members[0].id,
    expense_date: '2026-12-28',
    items: [
      { description: 'Pho bo tai', quantity: 1, amount_minor: 2900 },
      { description: 'Grilled squid', quantity: 1, amount_minor: 2200 },
    ],
  });
  return expense.id;
}

/** Types an amount, then measures the gap after the currency symbol and the room left over for the number. */
async function measureMoney(input: Locator, value: string): Promise<{ gap: number; spare: number }> {
  await input.fill(value);
  return input.evaluate((el: HTMLInputElement) => {
    const style = getComputedStyle(el);
    const text = document.createElement('span');
    text.textContent = el.value;
    text.style.cssText = 'position:absolute;visibility:hidden;white-space:pre';
    for (const key of ['fontFamily', 'fontSize', 'fontWeight', 'fontVariantNumeric', 'letterSpacing'] as const) {
      text.style[key] = style[key];
    }
    document.body.append(text);
    const number = text.getBoundingClientRect().width;
    text.remove();
    const box = el.getBoundingClientRect();
    const start = box.left + parseFloat(style.borderLeftWidth) + parseFloat(style.paddingLeft);
    const end = box.right - parseFloat(style.borderRightWidth) - parseFloat(style.paddingRight);
    const symbol = el.parentElement!.querySelector('.ei-money-pre')!.getBoundingClientRect();
    return { gap: start - symbol.right, spare: end - start - number };
  });
}

function amountFieldTests(currency: string, open: (page: Page) => Promise<Locator>): void {
  test(`${currency} amounts sit clear of the symbol and fit`, async ({ page, api, group }) => {
    await addDinner(api, group, currency);
    await openApp(page);
    const expense = await open(page);

    const check = async (name: string, input: Locator) => {
      const { gap, spare } = await measureMoney(input, '12345.67');
      expect.soft(gap, `${name}: gap after the symbol`).toBeGreaterThanOrEqual(3);
      expect.soft(spare, `${name}: room for the number`).toBeGreaterThanOrEqual(0);
    };

    await expense.getByText('Pho bo tai').hover();
    await expense.getByRole('button', { name: 'Edit Pho bo tai' }).click();
    await check('editing an item', expense.getByLabel('Line total'));
    await expense.getByRole('button', { name: 'Cancel', exact: true }).click();
    await expense.getByRole('button', { name: 'Add item' }).click();
    await check('adding an item', expense.getByLabel('Line total'));
    await expense.getByRole('button', { name: /^Tax & tip/ }).click();
    for (const label of ['Tax', 'Tip', 'Fees', 'Discount']) {
      await check(label, expense.getByLabel(label, { exact: true }));
    }
    await expense.getByLabel('Discount', { exact: true }).scrollIntoViewIfNeeded();
    await page.screenshot({ path: test.info().outputPath('amounts.png') });
  });
}

test.describe('itemized amount fields', () => {
  for (const currency of ['USD', 'CAD']) {
    amountFieldTests(currency, async (page) => {
      await page.locator('.et-mobile').getByText('Night market').click();
      return sheet(page, 'Expense details');
    });
  }
});

test.describe('itemized amount fields on desktop', () => {
  test.use(desktop);
  for (const currency of ['USD', 'CAD']) {
    amountFieldTests(currency, async (page) => {
      await page.getByRole('row', { name: /Night market/ }).hover();
      await page.getByRole('button', { name: 'Open details for Night market' }).click();
      return page.locator('aside.right-panel');
    });
  }
});

test('a long email stays inside its box in account settings', async ({ page, api }) => {
  const email = `bartholomew.featherstonehaugh+receipts${crypto.randomUUID().replaceAll('-', '')}@mail.example.com`;
  await api.call('POST', '/auth/register', { name: 'Alex Tester', email, password: 'password123!' });
  await api.addExpense(await api.createGroup(), 'Airport taxi', 2400);
  await openApp(page);
  await page.getByLabel('Open groups menu').click();
  await page.getByRole('button', { name: 'Alex Tester Settings' }).click();
  const value = sheet(page, 'Settings').getByText(email);
  await expect(value).toBeVisible();
  const spill = await value.evaluate((el) => {
    const range = document.createRange();
    range.selectNodeContents(el);
    const text = range.getBoundingClientRect();
    const box = el.getBoundingClientRect();
    return { x: text.right - box.right, top: box.top - text.top, bottom: text.bottom - box.bottom };
  });
  await page.screenshot({ path: test.info().outputPath('email.png') });
  expect(Math.max(spill.x, spill.top, spill.bottom)).toBeLessThanOrEqual(0);
});

test("a guest stages their own claim and sees the payable amount after Save", async ({ api, group, browser, baseURL }) => {
  const id = await addDinner(api, group, 'CAD');
  const { share_token } = await api.call<{ share_token: string }>('POST', `/expenses/${id}/share-link`, {});
  const context = await browser.newContext({ extraHTTPHeaders: { 'X-Forwarded-For': '9.9.9.10' } });
  const guest = new Api(context.request, baseURL!);
  await guest.register();
  await guest.call('POST', `/shared/${share_token}/join`, { display_name: 'Nora' });

  const page = await context.newPage();
  await page.goto('/privacy');
  await page.goto(`/e/${share_token}`);
  const action = page.locator('.se-sfoot-right');
  await expect(action).toHaveText('Tap items above');
  await page.getByRole('button', { name: 'Breakdown', exact: true }).click();
  const noraShare = page.locator('.ei-person').filter({ hasText: 'Nora' }).locator('.ei-amt');
  await expect(noraShare).toHaveText('CA$0.00');
  const claims: string[] = [];
  page.on('request', (request) => {
    if (request.method() === 'PUT' && request.url().endsWith('/claims')) claims.push(request.url());
  });
  const staged = page.locator('.claim-save-bar');
  await page.getByText('Pho bo tai').click();
  await expect(staged).toContainText('1 unsaved change');
  await expect(noraShare).toHaveText('CA$29.00');
  expect(claims).toEqual([]);
  await page.goBack();
  const prompt = page.getByRole('alertdialog', { name: 'Discard changes?' });
  await prompt.getByRole('button', { name: 'Keep editing' }).click();
  await expect(staged).toBeVisible();
  await expect(noraShare).toHaveText('CA$29.00');

  // On a short screen, scrolling into Breakdown pins Save below the shared receipt header.
  const viewport = page.viewportSize()!;
  await page.setViewportSize({ width: 390, height: 340 });
  await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
  await expect(staged).toBeInViewport({ ratio: 0.99 });
  await expect.poll(async () => {
    const header = await page.locator('.se-head').boundingBox();
    const bar = await staged.boundingBox();
    return Math.round(bar!.y - header!.y - header!.height);
  }).toBe(8);
  await page.setViewportSize(viewport);

  // Record the pay footer when it returns after Save.
  await page.evaluate(() => {
    const seen: string[] = [];
    Object.assign(window, { footerSaid: seen });
    new MutationObserver(() => {
      const text = document.querySelector('.se-sfoot-right')?.textContent?.trim();
      if (text) seen.push(text);
    }).observe(document.body, {
      childList: true,
      characterData: true,
      subtree: true,
    });
  });
  // Hold the re-read back, so whatever shows between the claim's answer and the new amount stays up.
  let release = () => {};
  const held = new Promise<void>((resolve) => (release = resolve));
  await page.route(/\/api\/v1\/shared\//, async (route) => {
    await held;
    await route.continue();
  });
  const claimed = page.waitForResponse((r) => r.request().method() === 'PUT' && r.url().endsWith(`/expenses/${id}/claims`));
  await staged.getByRole('button', { name: 'Save', exact: true }).click();
  expect((await claimed).ok()).toBe(true);
  await expect(staged).toBeHidden();
  expect(claims).toHaveLength(1);
  await expect(page.locator('.se-f-amt')).toHaveText('CA$29.00');
  await expect(action).toHaveText('Updating…');
  release();

  await expect(action).toHaveText('Copy CA$29.00');
  await page.screenshot({ path: test.info().outputPath('claimed.png') });
  const said = await page.evaluate(() => (window as unknown as { footerSaid: string[] }).footerSaid);
  expect([...new Set(said)]).toEqual(['Updating…', 'Copy CA$29.00']);
  await context.close();
});
