import type { Page } from '@playwright/test';
import { bar, composer, expect, openApp, openComposer, sheet, test } from './fixtures';

/** The floating bottom bar, and that no text field is small enough to make iOS zoom. */

const addButton = (page: Page) => page.getByRole('button', { name: 'Add an expense' });
const balancesButton = (page: Page) => bar(page).getByRole('button', { name: 'Balances' });

test.describe('bottom bar', () => {
  test.beforeEach(async ({ page, group }) => {
    expect(group.id).toBeTruthy();
    await openApp(page);
    await expect(bar(page)).toBeVisible();
  });

  const overlays: Record<string, { open: (page: Page) => Promise<void>; close: (page: Page) => Promise<unknown> }> = {
    composer: { open: openComposer, close: (page) => page.goBack() },
    'scan screen': {
      open: (page) => bar(page).getByRole('button', { name: 'Scan receipt' }).click(),
      close: (page) => page.keyboard.press('Escape'),
    },
    balances: { open: (page) => balancesButton(page).click(), close: (page) => page.keyboard.press('Escape') },
    'groups drawer': {
      open: (page) => page.getByLabel('Open groups menu').click(),
      close: (page) => page.goBack(),
    },
    'group settings': {
      open: (page) => page.getByLabel(/^Group settings/).first().click(),
      close: (page) => page.keyboard.press('Escape'),
    },
    'emoji picker': { open: (page) => page.locator('.gh-emoji-btn').click(), close: (page) => page.goBack() },
    'command palette': { open: (page) => page.keyboard.press('/'), close: (page) => page.goBack() },
  };

  for (const [name, { open, close }] of Object.entries(overlays)) {
    test(`hides while the ${name} is open`, async ({ page }) => {
      await open(page);
      await expect(bar(page)).toBeHidden();
      await close(page);
      await expect(bar(page)).toBeVisible();
    });
  }

  test('focus goes back to the button that opened the overlay', async ({ page }) => {
    await openComposer(page);
    await expect(page.getByLabel('Description')).toBeFocused();
    await page.goBack();
    await expect(addButton(page)).toBeFocused();
    await balancesButton(page).click();
    await expect(bar(page)).toBeHidden();
    await page.keyboard.press('Escape');
    await expect(balancesButton(page)).toBeFocused();
  });

  test('tapping Add focuses the title before the tap returns', async ({ page }) => {
    // `click()` from script runs handlers with no microtasks in between, so anything awaited would show up here.
    const focused = await addButton(page).evaluate((button: HTMLElement) => {
      button.click();
      return document.activeElement?.getAttribute('data-demo');
    });
    expect(focused).toBe('qa-title');
    await expect(composer(page)).toBeInViewport({ ratio: 1 });
  });
});

test('the last expense scrolls clear of the bar', async ({ page, api, group }) => {
  for (let i = 1; i <= 14; i += 1) await api.addExpense(group, `Coffee ${i}`, 100 * i);
  await openApp(page);
  const rows = page.locator('.et-mobile').getByText(/^(Coffee \d+|Groceries|Airport taxi)$/);
  await expect(rows).toHaveCount(16);
  await rows.last().evaluate((el) => {
    for (let box = el.parentElement; box; box = box.parentElement) box.scrollTop = box.scrollHeight;
  });
  const row = await rows.last().evaluate((el) => (el.closest('button, li, article, [role="button"]') ?? el).getBoundingClientRect().bottom);
  expect(row).toBeLessThanOrEqual((await bar(page).boundingBox())!.y);
});

for (const viewport of [
  { width: 393, height: 660 },
  { width: 852, height: 393 },
]) {
  test.describe(`text fields at ${viewport.width}x${viewport.height}`, () => {
    test.use({ viewport });

    const screens: Record<string, (page: Page) => Promise<unknown>> = {
      composer: (page) => page.keyboard.press('c'),
      'exact split': async (page) => {
        await page.keyboard.press('c');
        if (viewport.width < 768) {
          await composer(page).getByRole('button', { name: /^Split:/ }).click();
          return composer(page).getByRole('button', { name: 'Exact', exact: true }).click();
        }
        await page.locator('.qa-bar').getByRole('button', { name: /split/i }).first().click();
        return page.locator('.sp-popover').getByRole('tab', { name: 'Exact' }).click();
      },
      'create group': (page) => page.keyboard.press('g'),
      invite: (page) => page.keyboard.press('i'),
      'command palette': (page) => page.keyboard.press('/'),
      'enter by hand': async (page) => {
        await page.keyboard.press('r');
        await page.getByRole('dialog', { name: 'Add items' }).getByText(/enter (by hand|manually)/i).click();
      },
    };

    for (const [name, open] of Object.entries(screens)) {
      test(name, async ({ page, group }) => {
        expect(group.id).toBeTruthy();
        await openApp(page);
        await open(page);
        const sizes = () =>
          page.evaluate(() =>
            [...document.querySelectorAll('input, textarea')]
              .filter((el) => !/^(checkbox|radio|file|hidden)$/.test((el as HTMLInputElement).type))
              .filter((el) => el.checkVisibility({ visibilityProperty: true, opacityProperty: true }) && !el.closest('[inert]'))
              .map((el) => [el.getAttribute('aria-label') ?? el.id, parseFloat(getComputedStyle(el).fontSize)] as const),
          );
        await expect.poll(async () => (await sizes()).length).toBeGreaterThan(0);
        expect((await sizes()).filter(([, size]) => size < 16)).toEqual([]);
      });
    }
  });
}

test('signing in has no field small enough to zoom', async ({ page }) => {
  await page.goto('/login');
  await expect(page.getByLabel('Password', { exact: true })).toBeVisible();
  const sizes = await page
    .locator('input:visible')
    .evaluateAll((els) => els.map((el) => parseFloat(getComputedStyle(el).fontSize)));
  expect(sizes.length).toBeGreaterThan(0);
  expect(Math.min(...sizes)).toBeGreaterThanOrEqual(16);
});
