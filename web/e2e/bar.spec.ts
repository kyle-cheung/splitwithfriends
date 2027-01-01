import type { Page } from '@playwright/test';
import { bar, composer, expect, openApp, openComposer, test } from './fixtures';

/** The floating bottom bar, and that no text field is small enough to make iOS zoom. */

const addButton = (page: Page) => page.getByRole('button', { name: 'Add an expense' });
const balancesButton = (page: Page) => bar(page).getByRole('button', { name: 'Balances' });

test.describe('bottom bar', () => {
  test.beforeEach(async ({ page, group }) => {
    expect(group.id).toBeTruthy();
    await openApp(page);
    await expect(bar(page)).toBeVisible();
  });

  test('hides while a sheet or drawer overlay is open and returns when closed', async ({ page }) => {
    await openComposer(page);
    await expect(bar(page)).toBeHidden();
    await page.goBack();
    await expect(bar(page)).toBeVisible();

    await page.getByLabel('Open groups menu').click();
    await expect(bar(page)).toBeHidden();
    await page.goBack();
    await expect(bar(page)).toBeVisible();
  });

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

test('text fields on app and login stay at least 16px so iOS does not zoom', async ({ page, group }) => {
  expect(group.id).toBeTruthy();
  const smallInputs = () =>
    page.evaluate(() =>
      [...document.querySelectorAll('input, textarea')]
        .filter((el) => !/^(checkbox|radio|file|hidden)$/.test((el as HTMLInputElement).type))
        .filter((el) => el.checkVisibility({ visibilityProperty: true, opacityProperty: true }) && !el.closest('[inert]'))
        .map((el) => [el.getAttribute('aria-label') ?? el.id, parseFloat(getComputedStyle(el).fontSize)] as const),
    );

  await openApp(page);
  await openComposer(page);
  await expect.poll(async () => (await smallInputs()).length).toBeGreaterThan(0);
  expect((await smallInputs()).filter(([, size]) => size < 16)).toEqual([]);

  await page.context().clearCookies();
  await page.goto('/login');
  await expect(page.getByLabel('Password', { exact: true })).toBeVisible();
  await expect.poll(async () => (await smallInputs()).length).toBeGreaterThan(0);
  expect((await smallInputs()).filter(([, size]) => size < 16)).toEqual([]);
});
