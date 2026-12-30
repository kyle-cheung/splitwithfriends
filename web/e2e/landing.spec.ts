import { expect, sheet, test } from './fixtures';

test("the demo's composer stays inside its phone and leaves the page alone", async ({ page }) => {
  await page.goto('/privacy');
  await page.emulateMedia({ reducedMotion: 'reduce' }); // No autoplay to race with.
  await page.goto('/');
  const phone = page.locator('.phone-screen');
  await phone.scrollIntoViewIfNeeded();
  const before = await page.evaluate(() => [history.length, scrollY]);
  await phone.locator('[data-demo="qa-trigger"]').click();
  const composer = sheet(page, 'New expense');
  await expect(composer).toBeVisible();

  const [inner, outer] = [(await composer.boundingBox())!, (await phone.boundingBox())!];
  expect(inner.y).toBeGreaterThan(outer.y);
  expect(inner.y + inner.height).toBeLessThanOrEqual(outer.y + outer.height + 1);
  expect(await page.evaluate(() => getComputedStyle(document.documentElement).overflowY)).not.toBe('hidden');
  expect(await page.evaluate(() => [history.length, scrollY])).toEqual(before);

  await page.goBack({ waitUntil: 'commit' });
  await expect(page).toHaveURL(/\/privacy$/);
});

test('the demo plays through to balances', async ({ page }) => {
  test.setTimeout(60_000);
  await page.goto('/');
  const phone = page.locator('.phone-screen');
  await phone.scrollIntoViewIfNeeded();
  await expect(sheet(page, 'New expense')).toBeVisible({ timeout: 20_000 });
  await expect(phone.getByRole('dialog', { name: 'Balances' })).toBeVisible({ timeout: 30_000 });
  await expect(phone.locator('.phone-list').getByText('Ramen in Ebisu').first()).toBeAttached();
  await expect(phone.locator('[data-demo^="bp-member-"][aria-expanded="true"]')).toBeVisible({ timeout: 10_000 });
  await expect(page.locator('.phone-frame.is-playing')).toHaveCount(0, { timeout: 10_000 });
});

test("the demo's expense form opens, cancels and closes inside its phone", async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.goto('/');
  const phone = page.locator('.phone-screen');
  await phone.scrollIntoViewIfNeeded();
  await phone.locator('.phone-list .et-mobile [role="button"], .phone-list .et-m-row').first().click();
  const detail = phone.getByRole('dialog', { name: 'Expense details' });
  await detail.getByRole('button', { name: 'Edit', exact: true }).click();
  await detail.getByRole('textbox', { name: 'Title' }).fill('Changed');
  const save = (await detail.getByRole('button', { name: 'Save changes' }).boundingBox())!;
  const screen = (await phone.boundingBox())!;
  expect(save.y + save.height).toBeLessThanOrEqual(screen.y + screen.height);
  await detail.locator('footer').getByRole('button', { name: 'Cancel' }).click();
  await expect(page.getByRole('alertdialog')).toHaveCount(0);
  await expect(detail.getByRole('button', { name: 'Edit', exact: true })).toBeVisible();
  await detail.getByRole('button', { name: 'Expenses' }).click();
  await expect(detail).toBeHidden();
});
