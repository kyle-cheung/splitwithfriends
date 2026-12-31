/** The landing page's Night out demo (kata `8s27`): skip whoever wasn't there. */
import type { Locator, Page } from '@playwright/test';
import { expect, sheet, test } from './fixtures';

const phoneScreen = (page: Page) => page.locator('.phone-screen');
const playing = (page: Page) => page.locator('.phone-frame.is-playing');
const rows = (page: Page) => phoneScreen(page).locator('.phone-list [data-demo^="expense-card-"]');
const composer = (page: Page) => sheet(page, 'New expense');
const member = (page: Page, id: string) => composer(page).locator(`[data-demo="split-member-${id}"]`);
const EVERYONE = ['m-julian', 'm-joe', 'm-jay', 'm-eric', 'm-sal', 'm-sandi'] as const;
const STAYED = EVERYONE.filter((id) => id !== 'm-sandi');
/** The member's whole row, which holds the checkbox and the share beside it. */
const memberRow = (page: Page, id: string) => member(page, id).locator('..');

/** Set `SHOT_DIR` to keep screenshots of the result for review. */
async function shoot(page: Page, name: string): Promise<void> {
  if (process.env.SHOT_DIR) await page.screenshot({ path: `${process.env.SHOT_DIR}/${name}.png` });
}

/** Every `/api/` request from now on. Called once the page has loaded: the app shell asks who is signed in. */
async function recordApiCalls(page: Page): Promise<string[]> {
  await page.waitForLoadState('networkidle');
  const calls: string[] = [];
  page.on('request', (req) => {
    if (new URL(req.url()).pathname.startsWith('/api/')) calls.push(`${req.method()} ${req.url()}`);
  });
  return calls;
}

async function pickNightOut(page: Page): Promise<void> {
  await page
    .getByRole('radiogroup', { name: 'Live phone demo scenario' })
    .getByRole('radio', { name: 'Night out' })
    .click();
  await expect(phoneScreen(page).locator('.phone-gh-name')).toHaveText('Night Out');
}

async function expectInside(inner: Locator, outer: Locator): Promise<void> {
  const [a, b] = [await inner.boundingBox(), await outer.boundingBox()];
  expect(a && b, 'both have a box').toBeTruthy();
  expect(a!.y).toBeGreaterThanOrEqual(b!.y);
  expect(a!.y + a!.height).toBeLessThanOrEqual(b!.y + b!.height + 1);
}

const VIEWPORTS = [
  { name: '360px', width: 360, height: 740, shot: null },
  { name: '393px', width: 393, height: 852, shot: '8s27-mobile' },
  { name: 'desktop', width: 1280, height: 800, shot: '8s27-desktop' },
] as const;

for (const vp of VIEWPORTS) {
  test(`Night out plays through at ${vp.name}: Sandi leaves the split, without calling the API`, async ({ page }) => {
    test.setTimeout(60_000);
    await page.setViewportSize({ width: vp.width, height: vp.height });
    await page.goto('/');
    const calls = await recordApiCalls(page);
    await phoneScreen(page).scrollIntoViewIfNeeded();
    await pickNightOut(page);

    // The resting list already says Sandi went home without Julian, who is holding the phone
    await expect(phoneScreen(page).locator('.phone-gh')).toContainText('Julian, Joe, Jay, Eric, Sal, Sandi');
    await expect(rows(page).first()).toContainText('Sandi’s ride home');
    await expect(rows(page).first()).toContainText('You weren’t in this split');

    // Six people at $15.00, all of them on screen
    await expect(member(page, 'm-sandi')).toBeVisible({ timeout: 20_000 });
    await expect(composer(page).locator('[data-demo="qa-payer"]')).toHaveAccessibleName('Paid by Joe');
    for (const id of EVERYONE) {
      await expect(memberRow(page, id)).toContainText('$15.00');
    }

    // Sandi comes out and the other five become $18.00. The tap scrolled her row into view.
    await expect(member(page, 'm-sandi')).toHaveAttribute('aria-checked', 'false', { timeout: 5_000 });
    await expectInside(member(page, 'm-sandi'), phoneScreen(page));
    await expect(memberRow(page, 'm-sandi')).toContainText('–');
    for (const id of STAYED) {
      await expect(memberRow(page, id)).toContainText('$18.00');
    }
    await expect(composer(page).locator('[data-demo="qa-split"]')).toHaveAccessibleName('Split: Equally, 5 of 6');
    if (vp.shot) await shoot(page, `${vp.shot}-split`);

    // Added: the new row sits on top, the ride just below it
    await expect(composer(page)).toBeHidden({ timeout: 5_000 });
    await expect(rows(page).first()).toContainText('Nightcap');
    await expect(rows(page).first()).toContainText('$90.00');
    await expect(rows(page).first()).toContainText('Joe lent you $18.00');
    await expect(rows(page).nth(1)).toContainText('You weren’t in this split');
    if (vp.shot) {
      await expect(page.locator('.phone-tip.is-on')).toHaveCount(0);
      await shoot(page, vp.shot);
    }

    expect(calls).toEqual([]);
  });
}

test('tapping the split while Night out plays hands it over with Sandi still in', async ({ page }) => {
  await page.goto('/');
  await phoneScreen(page).scrollIntoViewIfNeeded();
  await pickNightOut(page);

  // The script holds on the six-way split before it reaches Sandi, so this tap lands first
  await expect(member(page, 'm-sandi')).toBeVisible({ timeout: 20_000 });
  await member(page, 'm-jay').click();
  await expect(playing(page)).toHaveCount(0);
  await expect(page.locator('.phone-tip.is-on')).toHaveCount(0);

  await page.waitForTimeout(3_000);
  await expect(member(page, 'm-sandi')).toHaveAttribute('aria-checked', 'true');
  await expect(member(page, 'm-jay')).toHaveAttribute('aria-checked', 'false');
  await expect(memberRow(page, 'm-sandi')).toContainText('$18.00');
  await expect(composer(page)).toBeVisible();
  await expect(rows(page).first()).toContainText('Sandi’s ride home');
});

test('under reduced motion, Night out rests on a list that tells the story by itself', async ({ page }) => {
  await page.emulateMedia({ reducedMotion: 'reduce' });
  await page.goto('/');
  await phoneScreen(page).scrollIntoViewIfNeeded();
  await pickNightOut(page);
  await page.waitForTimeout(1_500);

  await expect(playing(page)).toHaveCount(0);
  await expect(composer(page)).toHaveCount(0);
  await expect(rows(page)).toHaveCount(4);
  await expect(rows(page).first()).toContainText('Sandi’s ride home');
  await expect(rows(page).first()).toContainText('You weren’t in this split');
  await expect(rows(page).nth(1)).toContainText('Joe lent you $20.00');
  await expect(rows(page).nth(2)).toContainText('Sandi lent you $18.00');
  await expect(rows(page).nth(3)).toContainText('Jay lent you $14.00');
});
