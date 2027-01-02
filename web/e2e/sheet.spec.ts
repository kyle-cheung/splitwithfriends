import type { Page } from '@playwright/test';
import { drag, expect, expectBackLeaves, fakeViewport, flick, harnessURL, settled, sheet, test } from './fixtures';

/** Shared sheet, overlay stack and close guard, on the harness page. App screens are in overlays.spec.ts. */

async function openHarness(page: Page): Promise<void> {
  await page.goto(`${harnessURL}/?before`);
  await page.goto(`${harnessURL}/`);
  await page.getByRole('button', { name: 'Open first' }).waitFor();
}

const first = (page: Page) => sheet(page, 'First sheet');
const second = (page: Page) => sheet(page, 'Second sheet');
const prompt = (page: Page) => page.getByRole('alertdialog', { name: 'Discard changes?' });

test.describe('history', () => {
  test.beforeEach(async ({ page }) => {
    await openHarness(page);
    await page.getByRole('button', { name: 'Open first' }).click();
    await expect(first(page)).toBeVisible();
  });

  test('Back closes nested sheets one at a time, then leaves', async ({ page }) => {
    await page.getByRole('button', { name: 'Open second' }).click();
    await expect(second(page)).toBeVisible();
    await page.goBack();
    await expect(second(page)).toBeHidden();
    await expect(first(page)).toBeVisible();
    await page.goBack();
    await expect(first(page)).toBeHidden();
    await expectBackLeaves(page, '\\?before');
  });

  for (const [how, close] of Object.entries({
    X: (page: Page) => first(page).getByRole('button', { name: 'Close' }).click(),
    backdrop: (page: Page) => page.mouse.click(190, 12),
    Escape: (page: Page) => page.keyboard.press('Escape'),
    Cancel: (page: Page) => first(page).getByRole('button', { name: 'Cancel' }).click(),
    drag: (page: Page) => drag(page, first(page).locator('[data-sheet-handle]'), 260),
    flick: (page: Page) => flick(first(page).getByText('First sheet')),
  })) {
    test(`closing by ${how} leaves no extra entry`, async ({ page }) => {
      await close(page);
      await expect(first(page)).toBeHidden();
      await page.waitForTimeout(200);
      await expectBackLeaves(page, '\\?before');
    });
  }

  test('a sheet that replaces another in one tick takes over its entry', async ({ page }) => {
    const length = await page.evaluate(() => history.length);
    await page.getByRole('button', { name: 'Swap for second' }).click();
    await expect(second(page)).toBeVisible();
    await expect(first(page)).toBeHidden();
    await page.waitForTimeout(200);
    expect(await page.evaluate(() => history.length)).toBe(length);
    await page.goBack();
    await expect(second(page)).toBeHidden();
    await expectBackLeaves(page, '\\?before');
  });

  test('closing both nested sheets at once leaves no extra entries', async ({ page }) => {
    await page.getByRole('button', { name: 'Open second' }).click();
    await expect(second(page)).toBeVisible();
    await page.keyboard.press('Escape');
    await page.keyboard.press('Escape');
    await expect(first(page)).toBeHidden();
    await page.waitForTimeout(300);
    await expectBackLeaves(page, '\\?before');
  });

  test('reloading shows the page without the sheet, one Back from leaving', async ({ page }) => {
    await page.reload();
    await expect(page.getByRole('button', { name: 'Open first' })).toBeVisible();
    await expect(first(page)).toBeHidden();
    await page.waitForTimeout(300);
    await expectBackLeaves(page, '\\?before');
  });

  test('reloading and reopening straight away still takes one Back to close', async ({ page }) => {
    await page.reload();
    await page.getByRole('button', { name: 'Open first' }).click();
    await expect(first(page)).toBeVisible();
    await page.waitForTimeout(300);
    await page.goBack();
    await expect(first(page)).toBeHidden();
    await expectBackLeaves(page, '\\?before');
  });

  test('a route pushed while a sheet is open survives it closing, and Back lands on the page itself', async ({
    page,
  }) => {
    await page.getByRole('button', { name: 'Go to another page' }).click();
    await expect(first(page)).toBeHidden();
    await page.waitForTimeout(300);
    await expect(page).toHaveURL(/\/elsewhere$/);
    await page.goBack();
    await expect(page).toHaveURL(`${harnessURL}/`);
    await page.waitForTimeout(300);
    await expectBackLeaves(page, '\\?before');
  });

  test('Forward after closing reopens nothing and leaves nothing behind', async ({ page }) => {
    await page.goBack();
    await expect(first(page)).toBeHidden();
    await page.goForward();
    await page.waitForTimeout(300);
    await expect(first(page)).toBeHidden();
    await expectBackLeaves(page, '\\?before');
  });
});

test.describe('close guard', () => {
  test.beforeEach(async ({ page }) => {
    await openHarness(page);
    await page.getByRole('button', { name: 'Open first' }).click();
    await page.getByLabel('First field').fill('unsaved');
  });

  for (const [how, close] of Object.entries({
    Back: (page: Page) => page.goBack(),
    X: (page: Page) => first(page).getByRole('button', { name: 'Close' }).click(),
    backdrop: (page: Page) => page.mouse.click(190, 12),
    Escape: (page: Page) => page.keyboard.press('Escape'),
    Cancel: (page: Page) => first(page).getByRole('button', { name: 'Cancel' }).click(),
    drag: (page: Page) => drag(page, first(page).locator('[data-sheet-handle]'), 260),
  })) {
    test(`${how} asks before discarding`, async ({ page }) => {
      await close(page);
      await expect(prompt(page)).toBeVisible();
      await prompt(page).getByRole('button', { name: 'Keep editing' }).click();
      await expect(prompt(page)).toBeHidden();
      await expect(page.getByLabel('First field')).toHaveValue('unsaved');
      await expect(first(page)).toBeInViewport({ ratio: 0.9 });

      await close(page);
      await prompt(page).getByRole('button', { name: 'Discard' }).click();
      await expect(first(page)).toBeHidden();
      await page.waitForTimeout(300);
      await expectBackLeaves(page, '\\?before');
    });
  }

  test('Back on the question keeps editing', async ({ page }) => {
    await page.goBack();
    await expect(prompt(page)).toBeVisible();
    await page.waitForTimeout(200);
    await page.goBack();
    await expect(prompt(page)).toBeHidden();
    await expect(first(page)).toBeVisible();
    await page.waitForTimeout(200);
    await page.goBack();
    await expect(prompt(page)).toBeVisible();
  });

  test('nothing closes it while saving, and finishing never asks', async ({ page }) => {
    await page.getByRole('button', { name: 'Start saving' }).click();
    await expect(first(page).getByRole('button', { name: 'Close' })).toBeDisabled();
    await page.keyboard.press('Escape');
    await page.mouse.click(190, 12);
    await drag(page, first(page).locator('[data-sheet-handle]'), 260);
    await page.goBack();
    await page.waitForTimeout(300);
    await expect(first(page)).toBeInViewport({ ratio: 0.9 });
    await expect(prompt(page)).toBeHidden();
    await page.getByRole('button', { name: 'Finish saving' }).click();
    await expect(first(page)).toBeHidden();
    await page.waitForTimeout(300);
    await expectBackLeaves(page, '\\?before');
  });
});

test.describe('layout', () => {
  test('stays above the keyboard with the footer pinned and the field in view', async ({ page }) => {
    await fakeViewport.install(page);
    await openHarness(page);
    await page.getByRole('button', { name: 'Open first' }).click();
    await settled(first(page));
    await page.getByLabel('Last field').focus();
    await fakeViewport.set(page, { height: 320, offsetTop: 90 });

    const save = page.getByRole('button', { name: 'Save' });
    await expect.poll(async () => bottom(await save.boundingBox())).toBeLessThanOrEqual(410);
    expect(bottom(await first(page).boundingBox())).toBe(410);
    expect((await first(page).boundingBox())!.y).toBeGreaterThanOrEqual(90);
    const field = (await page.getByLabel('Last field').boundingBox())!;
    expect(bottom(field)).toBeLessThanOrEqual((await save.boundingBox())!.y);

    await fakeViewport.set(page, { height: 660, offsetTop: 0 });
    await expect.poll(async () => bottom(await first(page).boundingBox())).toBe(660);
  });

  test('pinch-zoom is not mistaken for a keyboard', async ({ page }) => {
    await fakeViewport.install(page);
    await openHarness(page);
    await page.getByRole('button', { name: 'Open first' }).click();
    await page.waitForTimeout(350);
    const before = await first(page).boundingBox();
    await fakeViewport.set(page, { height: 330, offsetTop: 200, scale: 2 });
    await page.waitForTimeout(100);
    expect(await first(page).boundingBox()).toEqual(before);
    // Zoomed with the keyboard up: 160 * 2 is the room really left.
    await fakeViewport.set(page, { height: 160, offsetTop: 200, scale: 2 });
    await expect.poll(async () => bottom(await first(page).boundingBox())).toBe(320);
  });

  test('locks the page behind and puts it back where it was', async ({ page }) => {
    await openHarness(page);
    await page.evaluate(() => scrollTo(0, 40));
    await page.getByRole('button', { name: 'Open first' }).click();
    await expect(first(page)).toBeVisible();
    await page.mouse.move(190, 12);
    await page.evaluate(() => scrollTo(0, 40));
    expect(await page.evaluate(() => getComputedStyle(document.documentElement).overflowY)).toBe('hidden');
    await page.keyboard.press('Escape');
    await expect(first(page)).toBeHidden();
    expect(await page.evaluate(() => scrollY)).toBe(40);
    expect(await page.evaluate(() => getComputedStyle(document.documentElement).overflowY)).not.toBe('hidden');
  });

  test('a short drag springs back', async ({ page }) => {
    await openHarness(page);
    await page.getByRole('button', { name: 'Open first' }).click();
    await page.waitForTimeout(350);
    // Only the top edge: the width changes if the page's scrollbar goes away late.
    const top = async () => (await first(page).boundingBox())?.y;
    const before = await top();
    expect(before).toBeDefined();
    await drag(page, first(page).locator('[data-sheet-handle]'), 50);
    await expect.poll(top).toBe(before);
  });

  test('reduced motion skips the slide', async ({ page }) => {
    await page.emulateMedia({ reducedMotion: 'reduce' });
    await openHarness(page);
    await page.getByRole('button', { name: 'Open first' }).click();
    await expect(first(page)).toBeVisible();
    expect(await first(page).evaluate((el) => el.getAnimations().length)).toBe(0);
  });
});

test('content is mounted and focusable before the tap that opens it returns', async ({ page }) => {
  await openHarness(page);
  const trigger = page.getByRole('button', { name: 'Open in tap' });
  await trigger.click();
  await expect(trigger).toHaveAttribute('data-focused', 'First field');
  await expect(page.getByLabel('First field')).toBeFocused();
  await settled(first(page));
  await expect(first(page)).toBeInViewport({ ratio: 1 });
});

test('a dialog keeps its form when it turns into a sheet and back', async ({ page }) => {
  await page.setViewportSize({ width: 1024, height: 700 });
  await openHarness(page);
  await page.getByRole('button', { name: 'Open modal' }).click();
  const dialog = sheet(page, 'Dialog or sheet');
  const field = page.getByLabel('Modal field');
  await field.fill('kept');
  await field.evaluate((el) => (el.dataset.same = 'yes'));
  await expect.poll(async () => bottom(await dialog.boundingBox())).toBeLessThan(700);
  await settled(dialog);
  const desktopWidth = Math.round((await dialog.boundingBox())!.width);
  expect(desktopWidth).toBeLessThan(1024);

  await page.setViewportSize({ width: 393, height: 660 });
  await expect.poll(async () => (await dialog.boundingBox())!.width).toBe(393);
  expect(bottom(await dialog.boundingBox())).toBe(660);
  await expect(field).toHaveValue('kept');
  await expect(field).toHaveAttribute('data-same', 'yes');
  await page.goBack();
  await prompt(page).getByRole('button', { name: 'Keep editing' }).click();

  await page.setViewportSize({ width: 1024, height: 700 });
  await expect.poll(async () => Math.round((await dialog.boundingBox())!.width)).toBe(desktopWidth);
  await expect(field).toHaveValue('kept');
  await expect(field).toHaveAttribute('data-same', 'yes');
});

function bottom(box: { y: number; height: number } | null): number {
  return Math.round(box!.y + box!.height);
}
