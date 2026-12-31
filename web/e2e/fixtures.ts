import { readFileSync } from 'node:fs';
import { expect, test as base, type APIRequestContext, type Locator, type Page } from '@playwright/test';

export { expect };

export const harnessURL = `http://localhost:${process.env.E2E_HARNESS_PORT}`;

export interface Member {
  id: string;
  display_name: string;
}

export interface SeededGroup {
  id: string;
  name: string;
  members: Member[];
}

/** Talks to the API as the page's own signed-in user. */
export class Api {
  private csrf = '';

  constructor(
    private request: APIRequestContext,
    private origin: string,
  ) {}

  async call<T>(method: 'GET' | 'POST' | 'PUT' | 'PATCH' | 'DELETE', path: string, data?: unknown): Promise<T> {
    const res = await this.request.fetch(`/api/v1${path}`, {
      method,
      data,
      headers: { Origin: this.origin, 'X-CSRF-Token': this.csrf },
    });
    if (!res.ok()) throw new Error(`${method} ${path}: ${res.status()} ${await res.text()}`);
    if (res.status() === 204) return undefined as T;
    const body = await res.json();
    if (typeof body.csrf_token === 'string') this.csrf = body.csrf_token;
    return body as T;
  }

  register(): Promise<unknown> {
    const id = crypto.randomUUID();
    return this.call('POST', '/auth/register', {
      name: 'Alex Tester',
      email: `alex-${id}@example.com`,
      password: 'password123!',
    });
  }

  async createGroup(name = 'Lisbon trip', friends = ['Jay', 'Eric']): Promise<SeededGroup> {
    const created = await this.call<{ group?: { id: string }; id?: string }>('POST', '/groups', {
      name,
      default_currency: 'CAD',
      available_currencies: ['CAD', 'USD'],
      initial_members: friends,
    });
    const id = (created.group?.id ?? created.id)!;
    const list = await this.call<{ members?: Member[]; data?: Member[] } | Member[]>(
      'GET',
      `/groups/${id}/members`,
    );
    const members = Array.isArray(list) ? list : (list.members ?? list.data ?? []);
    return { id, name, members };
  }

  addExpense(group: SeededGroup, title: string, amountMinor: number, payer = 0): Promise<unknown> {
    return this.call('POST', `/groups/${group.id}/expenses`, {
      title,
      paid_currency: 'CAD',
      paid_amount_minor: amountMinor,
      paid_by_member_id: group.members[payer].id,
      split_type: 'equal',
      split_scope: 'all_group',
      expense_date: '2026-12-28',
      splits: group.members.map((m) => ({ member_id: m.id })),
    });
  }

  /** Two items, claimed by nobody, with a receipt photo. */
  async addItemizedExpense(group: SeededGroup, title: string): Promise<{ id: string }> {
    const photo = readFileSync(new URL('../public/icons/icon-192.png', import.meta.url));
    const scan = await this.request.post('/api/v1/receipts/scan', {
      multipart: { group_id: group.id, image: { name: 'receipt.png', mimeType: 'image/png', buffer: photo } },
      headers: { Origin: this.origin, 'X-CSRF-Token': this.csrf },
    });
    if (!scan.ok()) throw new Error(`scan: ${scan.status()} ${await scan.text()}`);
    const { receipt_id } = await scan.json();
    const detail = await this.call<{ expense: { id: string } }>(
      'POST',
      `/groups/${group.id}/expenses/itemized`,
      {
        title,
        paid_currency: 'CAD',
        settle_currency: 'CAD',
        paid_by_member_id: group.members[0].id,
        expense_date: '2026-12-28',
        receipt_id,
        items: [
          { description: 'Pho bo tai', quantity: 1, amount_minor: 2900 },
          { description: 'Grilled squid', quantity: 1, amount_minor: 2200 },
        ],
      },
    );
    return { id: detail.expense.id };
  }
}

interface Fixtures {
  api: Api;
  /** Signed in, with one group holding two expenses. `page` isn't opened yet. */
  group: SeededGroup;
}

export const test = base.extend<Fixtures>({
  // The server rate-limits by address, so every test gets its own.
  extraHTTPHeaders: async ({}, use) => {
    const byte = () => 1 + Math.floor(Math.random() * 250);
    await use({ 'X-Forwarded-For': `8.${byte()}.${byte()}.${byte()}` });
  },
  page: async ({ page }, use) => {
    await page.route(/fonts\.(googleapis|gstatic)\.com/, (route) => route.abort());
    const errors: string[] = [];
    page.on('pageerror', (e) => errors.push(e.message));
    await use(page);
    expect(errors, 'uncaught page errors').toEqual([]);
  },
  api: async ({ context, baseURL }, use) => {
    await use(new Api(context.request, baseURL!));
  },
  group: async ({ api }, use) => {
    await api.register();
    const group = await api.createGroup();
    await api.addExpense(group, 'Airport taxi', 2400);
    await api.addExpense(group, 'Groceries', 5310);
    await use(group);
  },
});

/** Opens the app, arriving from another page so that leaving it by mistake shows up in the URL. */
export async function openApp(page: Page): Promise<void> {
  await page.goto('/privacy');
  await page.goto('/');
  await expect(page.getByText('Airport taxi').locator('visible=true').first()).toBeVisible();
}

/** The number of entries behind this one can't be read, so check that a single Back gets there. */
export async function expectBackLeaves(page: Page, previousPath: string): Promise<void> {
  await page.goBack({ waitUntil: 'commit' });
  await expect(page).toHaveURL(new RegExp(`${previousPath}$`));
}

export const bar = (page: Page) => page.getByRole('group', { name: 'Group actions' });
export const composer = (page: Page) => sheet(page, 'New expense');
export const openComposer = (page: Page) => page.getByRole('button', { name: 'Add an expense' }).click();

export function sheet(page: Page, name: string): Locator {
  return page.getByRole('dialog', { name });
}

/** Resolves once the element has stopped moving. */
export async function settled(target: Locator): Promise<void> {
  await target.evaluate(async (el) => {
    // On a busy machine two frames can match mid-slide, so let the sheet's own animations finish first.
    const sliding = el.closest('[data-sheet-root]')?.getAnimations({ subtree: true }) ?? [];
    await Promise.allSettled(sliding.map((animation) => animation.finished));
    let last = NaN;
    while (last !== (last = el.getBoundingClientRect().top)) await new Promise(requestAnimationFrame);
  });
}

/** Resolves once this many open overlays own a history entry. A closed overlay gives its entry up a moment later. */
export async function historyDepth(page: Page, depth: number): Promise<void> {
  await expect.poll(() => page.evaluate(() => window.history.state?.rcOverlay?.depth ?? 0)).toBe(depth);
}

/** Presses on an element, pulls it down slowly and holds before letting go, so it never counts as a flick. */
export async function drag(page: Page, target: Locator, distance: number): Promise<void> {
  await settled(target);
  const steps = 12;
  const box = (await target.boundingBox())!;
  const x = box.x + box.width / 2;
  const y = box.y + box.height / 2;
  await page.mouse.move(x, y);
  await page.mouse.down();
  for (let i = 1; i <= steps; i += 1) {
    await page.mouse.move(x, y + (distance * i) / steps);
    await page.waitForTimeout(16);
  }
  await page.waitForTimeout(120);
  await page.mouse.up();
}

/**
 * A short pull at flick speed. Speed comes from event timestamps, which are set here because real ones depend on
 * how busy the machine is.
 */
export async function flick(target: Locator, distance = 60): Promise<void> {
  await settled(target);
  await target.evaluate((el, dy) => {
    const top = el.getBoundingClientRect().top + 4;
    const now = performance.now();
    const send = (type: string, clientY: number, timeStamp: number) => {
      const event = new PointerEvent(type, { clientY, isPrimary: true, bubbles: true, cancelable: true });
      Object.defineProperty(event, 'timeStamp', { value: timeStamp });
      el.dispatchEvent(event);
    };
    send('pointerdown', top, now);
    send('pointermove', top + dy, now + 30);
    send('pointerup', top + dy, now + 35);
  }, distance);
}

export interface FakeViewport {
  height?: number;
  offsetTop?: number;
  scale?: number;
}

/**
 * Playwright has no on-screen keyboard or pinch-zoom, so stand in for what they do to `visualViewport`.
 * Call `install` before the page loads. This checks our response to the numbers, not that iOS reports them.
 */
export const fakeViewport = {
  install: (page: Page) =>
    page.addInitScript(() => {
      const values: Required<Record<string, number>> = {};
      const fake = Object.assign(new EventTarget(), { set: (next: object) => Object.assign(values, next) });
      for (const key of ['height', 'width', 'offsetTop', 'offsetLeft', 'pageTop', 'pageLeft', 'scale']) {
        Object.defineProperty(fake, key, {
          get: () =>
            values[key] ?? { height: innerHeight, width: innerWidth, scale: 1 }[key as 'height'] ?? 0,
        });
      }
      Object.defineProperty(window, 'visualViewport', { value: fake, configurable: true });
    }),
  set: (page: Page, next: FakeViewport) =>
    page.evaluate((values) => {
      const vv = window.visualViewport as unknown as EventTarget & { set: (v: object) => void };
      vv.set(values);
      vv.dispatchEvent(new Event('resize'));
    }, next),
};
