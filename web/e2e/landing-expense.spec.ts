import { composer, expect, sheet, test } from './fixtures';

// The `page` fixture fails on uncaught errors, which is how opening the composer from inside an effect shows up.
test('an expense typed on the landing page reaches the composer after signup', async ({ page }) => {
  await page.goto('/');
  await page.getByRole('textbox').first().fill('Sushi dinner 120.50');
  await page.keyboard.press('Enter');
  await expect(page).toHaveURL(/\/signup$/);

  await page.getByPlaceholder('Your name').fill('Pat Test');
  await page.getByPlaceholder('Email address').fill(`pat-${crypto.randomUUID()}@example.com`);
  await page.getByPlaceholder(/^Password/).fill('password123!');
  await page.getByRole('button', { name: 'Create account' }).click();

  const create = sheet(page, 'Create group');
  await create.getByPlaceholder(/Vietnam Trip/).fill('Tokyo');
  await create.getByRole('button', { name: 'Create group' }).click();

  await expect(composer(page).locator('[data-demo="qa-title"]')).toHaveValue('Sushi dinner');
  await expect(composer(page).locator('[data-demo="qa-amount"]')).toHaveValue('120.50');
  await expect(composer(page).locator('[data-demo="qa-title"]')).toBeFocused();
});
