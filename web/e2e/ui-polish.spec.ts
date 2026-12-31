import { expect, test, type Api, type Member } from './fixtures';

async function setupGroup(api: Api) {
  await api.register();
  const created = await api.call<{ id?: string; group?: { id: string } }>('POST', '/groups', {
    name: 'Weekend',
    default_currency: 'CAD',
    available_currencies: ['CAD', 'USD'],
    initial_members: ['Mai'],
  });
  const groupId = (created.group?.id ?? created.id)!;
  const { members } = await api.call<{ members: Member[] }>('GET', `/groups/${groupId}/members`);
  const alex = members.find((m) => m.display_name.startsWith('Alex'))!;
  const mai = members.find((m) => m.display_name === 'Mai')!;

  const expA = await api.call<{ id: string }>('POST', `/groups/${groupId}/expenses`, {
    title: 'Ramen',
    paid_currency: 'CAD',
    paid_amount_minor: 4000,
    settle_currency: 'CAD',
    paid_by_member_id: mai.id,
    split_type: 'equal',
    split_scope: 'all_group',
    expense_date: '2026-12-28',
    splits: [
      { member_id: alex.id, share_minor: 2000 },
      { member_id: mai.id, share_minor: 2000 },
    ],
  });

  const expB = await api.call<{ id: string }>('POST', `/groups/${groupId}/expenses`, {
    title: 'Coffee',
    paid_currency: 'USD',
    paid_amount_minor: 1200,
    settle_currency: 'USD',
    paid_by_member_id: alex.id,
    split_type: 'equal',
    split_scope: 'all_group',
    expense_date: '2026-12-29',
    splits: [
      { member_id: alex.id, share_minor: 600 },
      { member_id: mai.id, share_minor: 600 },
    ],
  });

  return { groupId, alex, mai, expA, expB };
}

test.describe('Desktop UI polish (t0tk, 549e, tjna)', () => {
  test.use({ viewport: { width: 1280, height: 800 }, hasTouch: false, isMobile: false });

  test('t0tk: consistent colored avatar circles everywhere, with gray dashed unclaimed only on invite surfaces', async ({
    page,
    api,
  }) => {
    await setupGroup(api);
    await page.goto('/');

    const table = page.getByRole('table', { name: 'Expenses' });
    const ramenRow = table.getByRole('row').filter({ hasText: 'Ramen' });
    await expect(ramenRow).toBeVisible();

    // GroupHeader avatar stack: claimed Alex colored solid, unclaimed Mai gray dashed.
    const stackClaimed = page.locator('.group-header .stack-avatar:not(.unclaimed):not(.overflow)');
    const stackUnclaimed = page.locator('.group-header .stack-avatar.unclaimed');
    await expect(stackClaimed).toHaveCount(1);
    await expect(stackUnclaimed).toHaveCount(1);
    const alexHeaderColor = await stackClaimed.evaluate((el) => getComputedStyle(el).backgroundColor);
    expect(alexHeaderColor).not.toBe('rgb(243, 244, 246)');
    const stackUnclaimedStyle = await stackUnclaimed.evaluate((el) => {
      const s = getComputedStyle(el);
      return { bg: s.backgroundColor, borderStyle: s.borderTopStyle };
    });
    expect(stackUnclaimedStyle.bg).toBe('rgb(243, 244, 246)');
    expect(stackUnclaimedStyle.borderStyle).toBe('dashed');

    // GroupHeader members popover keeps unclaimed gray + dashed.
    await page.getByRole('button', { name: /Group members/ }).click();
    const popoverUnclaimed = page.locator('.gh-panel .member-avatar.unclaimed');
    await expect(popoverUnclaimed).toHaveCount(1);
    const popoverStyle = await popoverUnclaimed.evaluate((el) => {
      const s = getComputedStyle(el);
      return { bg: s.backgroundColor, borderStyle: s.borderTopStyle };
    });
    expect(popoverStyle.bg).toBe('rgb(243, 244, 246)');
    expect(popoverStyle.borderStyle).toBe('dashed');
    await page.keyboard.press('Escape');

    // ExpenseTable payer badge & split mini-avatars for unclaimed Mai are colored + solid.
    const payerBadge = ramenRow.locator('.et-paid-wrap .ps-trigger-badge');
    const maiColor = await payerBadge.evaluate((el) => {
      const s = getComputedStyle(el);
      return { bg: s.backgroundColor, borderStyle: s.borderTopStyle };
    });
    expect(maiColor.bg).not.toBe('rgb(243, 244, 246)');
    expect(maiColor.bg).not.toBe(alexHeaderColor);
    expect(maiColor.borderStyle).toBe('solid');

    const miniStyles = await ramenRow.locator('.et-mini-avatar').evaluateAll((els) =>
      els.map((el) => {
        const s = getComputedStyle(el);
        return { text: el.textContent?.trim(), bg: s.backgroundColor, borderStyle: s.borderTopStyle };
      }),
    );
    expect(miniStyles).toHaveLength(2);
    for (const st of miniStyles) {
      expect(st.borderStyle).toBe('solid');
      expect(st.bg).not.toBe('rgb(243, 244, 246)');
    }

    // BalancesPanel uses full pastel colored circles (no corner dots) matching the same palette.
    const bpAvatars = page.locator('.bp-root .bp-avatar');
    await expect(bpAvatars).toHaveCount(2);
    await expect(page.locator('.bp-root .bp-avatar-dot')).toHaveCount(0);
    const bpStyles = await bpAvatars.evaluateAll((els) =>
      els.map((el) => {
        const s = getComputedStyle(el);
        return { bg: s.backgroundColor, borderStyle: s.borderTopStyle };
      }),
    );
    expect(bpStyles.map((s) => s.bg).sort()).toEqual([alexHeaderColor, maiColor.bg].sort());
    for (const st of bpStyles) {
      expect(st.borderStyle).toBe('solid');
    }

    // Breakdown peer avatar also uses pastel solid circle.
    await page.locator('.bp-root .bp-member-btn').first().click();
    const peerAvatar = page.locator('.bp-peer-avatar').first();
    await expect(peerAvatar).toBeVisible();
    const peerStyle = await peerAvatar.evaluate((el) => {
      const s = getComputedStyle(el);
      return { bg: s.backgroundColor, borderStyle: s.borderTopStyle };
    });
    expect(peerStyle.borderStyle).toBe('solid');
    expect([alexHeaderColor, maiColor.bg]).toContain(peerStyle.bg);
    await page.keyboard.press('Escape');

    // InviteModal: claimed Alex is colored solid, unclaimed Mai stays gray dashed (in stack & expanded roster).
    await page.getByRole('button', { name: 'Invite members' }).click();
    const invClaimed = page.locator('.roster-wrap .avatar-stack .inv-avatar:not(.unclaimed)');
    const invUnclaimed = page.locator('.roster-wrap .avatar-stack .inv-avatar.unclaimed');
    await expect(invClaimed).toHaveCount(1);
    await expect(invUnclaimed).toHaveCount(1);
    const invClaimedStyle = await invClaimed.evaluate((el) => {
      const s = getComputedStyle(el);
      return { bg: s.backgroundColor, borderStyle: s.borderTopStyle };
    });
    expect(invClaimedStyle.bg).toBe(alexHeaderColor);
    expect(invClaimedStyle.borderStyle).toBe('solid');
    const invUnclaimedBorder = await invUnclaimed.evaluate((el) => getComputedStyle(el).borderTopStyle);
    expect(invUnclaimedBorder).toBe('dashed');
    await page.keyboard.press('Escape');

    // ExpenseInspector split breakdown renders colored circular avatars for participants.
    await ramenRow.hover();
    await page.getByRole('button', { name: 'Open details for Ramen' }).click();
    const partAvatars = page.locator('.ei-part-avatar');
    await expect(partAvatars).toHaveCount(2);
    const partStyles = await partAvatars.evaluateAll((els) =>
      els.map((el) => {
        const s = getComputedStyle(el);
        return { bg: s.backgroundColor, borderStyle: s.borderTopStyle };
      }),
    );
    expect(partStyles.map((s) => s.bg).sort()).toEqual([alexHeaderColor, maiColor.bg].sort());
    for (const st of partStyles) {
      expect(st.borderStyle).toBe('solid');
    }
  });

  test('549e + inspector close: Balances title and Expense inspector back button close the shelf directly', async ({
    page,
    api,
  }) => {
    await setupGroup(api);
    await page.goto('/');

    const titleBtn = page.getByRole('button', { name: 'Balances, hide panel' });
    await expect(titleBtn).toBeVisible();
    await expect(titleBtn).toContainText('Balances');

    // Total spend pill toggles breakdown drawer without closing shelf.
    const spendBtn = page.locator('.bp-header .bp-total-spend-btn');
    await expect(spendBtn).toBeVisible();
    await spendBtn.click();
    await expect(page.locator('.bp-spend-drawer')).toBeVisible();
    await expect(titleBtn).toBeVisible();

    // Clicking Balances title button collapses the shelf.
    const rightPanel = page.locator('aside.right-panel');
    const balancesToggle = page.getByRole('button', { name: 'Toggle balances' });
    await expect(balancesToggle).toHaveAttribute('aria-pressed', 'true');
    await titleBtn.click();
    await expect(rightPanel).toHaveClass(/collapsed/);
    await expect(rightPanel).toHaveAttribute('aria-hidden', 'true');
    await expect(balancesToggle).toHaveAttribute('aria-pressed', 'false');

    // Keyboard shortcut B reopens the shelf.
    await page.keyboard.press('b');
    await expect(rightPanel).not.toHaveClass(/collapsed/);
    await expect(balancesToggle).toHaveAttribute('aria-pressed', 'true');

    // Existing right-side close button still collapses the shelf.
    await page.getByRole('button', { name: 'Hide balances panel (B)' }).click();
    await expect(rightPanel).toHaveClass(/collapsed/);

    // Opening an expense inspector and clicking "< Expenses" closes the shelf directly (not back to Balances).
    const ramenRow = page.getByRole('table', { name: 'Expenses' }).getByRole('row').filter({ hasText: 'Ramen' });
    await ramenRow.hover();
    await page.getByRole('button', { name: 'Open details for Ramen' }).click();
    await expect(rightPanel).not.toHaveClass(/collapsed/);
    await rightPanel.getByRole('button', { name: 'Expenses' }).click();
    await expect(rightPanel).toHaveClass(/collapsed/);
    await expect(rightPanel).toHaveAttribute('aria-hidden', 'true');
  });

  test('tjna: change history starts collapsed, has inline chevron, lazy-fetches, hides stale count, and resets on switch', async ({
    page,
    api,
  }) => {
    const { expA, expB } = await setupGroup(api);
    const historyRequests: string[] = [];
    page.on('request', (req) => {
      if (req.url().includes('/history')) {
        historyRequests.push(req.url());
      }
    });

    await page.goto('/');
    const table = page.getByRole('table', { name: 'Expenses' });
    const ramenRow = table.getByRole('row').filter({ hasText: 'Ramen' });
    const coffeeRow = table.getByRole('row').filter({ hasText: 'Coffee' });
    await expect(ramenRow).toBeVisible();

    // Open Ramen inspector: Change History is collapsed and makes zero /history requests.
    await ramenRow.hover();
    await page.getByRole('button', { name: 'Open details for Ramen' }).click();
    const toggle = page.getByRole('button', { name: /Change History/ });
    await expect(toggle).toBeVisible();
    await expect(toggle).toHaveAttribute('aria-expanded', 'false');
    const panelId = await toggle.getAttribute('aria-controls');
    expect(panelId).toBeTruthy();
    await expect(page.locator(`#${panelId}`)).toBeHidden();
    expect(historyRequests).toHaveLength(0);

    // Chevron sits immediately next to the Change History text, not pushed to the far right edge.
    const labelBox = await toggle.locator('.ech-section-title span').boundingBox();
    const chevronBox = await toggle.locator('.ech-chevron').boundingBox();
    expect(labelBox).toBeTruthy();
    expect(chevronBox).toBeTruthy();
    expect(chevronBox!.x - (labelBox!.x + labelBox!.width)).toBeLessThan(24);

    // Expand Change History: fetches /history for Ramen, shows timeline and count.
    await toggle.click();
    await expect(toggle).toHaveAttribute('aria-expanded', 'true');
    await expect(page.locator(`#${panelId}`)).toBeVisible();
    await expect(page.locator(`#${panelId}`)).toContainText('created this expense');
    await expect(toggle.locator('.ech-section-sub')).toHaveText('1');
    expect(historyRequests.filter((u) => u.includes(expA.id))).toHaveLength(1);

    // Collapse hides the count badge (preventing stale counts) and re-expand uses cache.
    await toggle.click();
    await expect(toggle).toHaveAttribute('aria-expanded', 'false');
    await expect(toggle.locator('.ech-section-sub')).toHaveCount(0);
    await toggle.click();
    await expect(toggle).toHaveAttribute('aria-expanded', 'true');
    await expect(toggle.locator('.ech-section-sub')).toHaveText('1');
    expect(historyRequests.filter((u) => u.includes(expA.id))).toHaveLength(1);

    // Switch to Coffee: resets to collapsed and does not fetch Coffee history yet.
    await coffeeRow.hover();
    await page.getByRole('button', { name: 'Open details for Coffee' }).click();
    await expect(page.locator('.ei-title')).toHaveText('Coffee');
    await expect(toggle).toHaveAttribute('aria-expanded', 'false');
    await expect(page.locator(`#${panelId}`)).toBeHidden();
    expect(historyRequests.filter((u) => u.includes(expB.id))).toHaveLength(0);
  });
});

test.describe('Mobile UI polish (549e, tjna)', () => {
  test('mobile Balances sheet keeps plain title and Change History starts collapsed', async ({ page, api }) => {
    await setupGroup(api);
    await page.goto('/');

    // Open Balances sheet on mobile: title stays plain (not desktop back-arrow button).
    await page.getByRole('button', { name: /Balances/i }).click();
    await expect(page.locator('.bp-header .bp-title')).toBeVisible();
    await expect(page.locator('.bp-header .bp-title-btn')).toHaveCount(0);
    await page.locator('.bp-header .bp-close-btn').click();

    // Open Ramen sheet on mobile: Change History starts collapsed with >=44px tap target.
    await page.getByRole('button', { name: /Ramen/ }).click();
    const toggle = page.getByRole('button', { name: /Change History/ });
    await expect(toggle).toBeVisible();
    await expect(toggle).toHaveAttribute('aria-expanded', 'false');
    const box = await toggle.boundingBox();
    expect(box?.height ?? 0).toBeGreaterThanOrEqual(44);
  });
});
