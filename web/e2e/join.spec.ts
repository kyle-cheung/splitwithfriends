import type { Page } from '@playwright/test';
import { Api, expect, test, type Member } from './fixtures';

/** Opening an invite as someone with an account outside the group. */

test.use({ contextOptions: { reducedMotion: 'reduce' } });

interface SeatMember extends Member {
  user_id: string | null;
}

async function inviteToken(api: Api, groupId: string): Promise<string> {
  const { invite_token } = await api.call<{ invite_token: string }>('GET', `/groups/${groupId}/invites`);
  return invite_token;
}

/** Signs the page in as someone new, outside the group. */
async function becomeGuest(page: Page, baseURL: string): Promise<Api> {
  await page.context().clearCookies();
  const guest = new Api(page.context().request, baseURL);
  await guest.register();
  return guest;
}

async function openInviteAsGuest(page: Page, api: Api, groupId: string, baseURL: string): Promise<Api> {
  const token = await inviteToken(api, groupId);
  const guest = await becomeGuest(page, baseURL);
  await page.goto(`/join/${token}`);
  return guest;
}

async function membersOf(guest: Api, groupId: string): Promise<SeatMember[]> {
  const list = await guest.call<{ members?: SeatMember[] } | SeatMember[]>('GET', `/groups/${groupId}/members`);
  return Array.isArray(list) ? list : (list.members ?? []);
}

test('picking your name takes that seat and opens the group', async ({ page, api, group, baseURL }) => {
  const guest = await openInviteAsGuest(page, api, group.id, baseURL!);
  await expect(page.getByRole('heading', { name: 'Are you already on this list?' })).toBeVisible();

  await page.getByRole('button', { name: 'Jay', exact: true }).click();
  await expect(page).toHaveURL(`${baseURL}/`);
  await expect(page.getByText('Airport taxi').locator('visible=true').first()).toBeVisible();

  const members = await membersOf(guest, group.id);
  expect(members.find((m) => m.display_name === 'Jay')?.user_id).toBeTruthy();
  expect(members).toHaveLength(group.members.length);
});

test('joining as someone new adds you under the name you give', async ({ page, api, group, baseURL }) => {
  const guest = await openInviteAsGuest(page, api, group.id, baseURL!);
  await page.getByRole('button', { name: 'Join as someone new' }).click();
  await expect(page.getByRole('heading', { name: 'Join as someone new' })).toBeFocused();

  await page.getByLabel('Display name').fill('Nora');
  await page.getByRole('button', { name: 'Join group' }).click();
  await expect(page).toHaveURL(`${baseURL}/`);

  const members = await membersOf(guest, group.id);
  expect(members).toHaveLength(group.members.length + 1);
  expect(members.find((m) => m.display_name === 'Nora')?.user_id).toBeTruthy();
  expect(members.find((m) => m.display_name === 'Jay')?.user_id).toBeFalsy();
});

test('a dead invite says so, and a failed load offers a retry', async ({ page, api, group, baseURL }) => {
  const token = await inviteToken(api, group.id);
  await becomeGuest(page, baseURL!);
  await page.goto('/join/not-a-real-invite-token');
  await expect(page.getByRole('heading', { name: 'This invite is no longer active' })).toBeVisible();
  await expect(page.getByRole('button', { name: 'Try again' })).toHaveCount(0);

  let failNext = true;
  await page.route('**/api/v1/join/*', async (route) => {
    if (failNext && route.request().method() === 'GET') {
      failNext = false;
      await route.fulfill({
        status: 503,
        contentType: 'application/json',
        body: JSON.stringify({ error: { code: 'UNAVAILABLE', message: 'Try later' } }),
      });
      return;
    }
    await route.continue();
  });
  await page.goto(`/join/${token}`);
  await expect(page.getByRole('heading', { name: 'This invite is no longer active' })).toHaveCount(0);
  await page.getByRole('button', { name: 'Try again' }).click();
  await expect(page.getByRole('heading', { name: 'Are you already on this list?' })).toBeVisible();
});
