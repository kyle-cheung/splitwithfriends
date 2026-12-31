/** Friday dinner: everyone pays for what they ate. Script and storyboard: kata `p3j3`. */
import type { Group, GroupMember } from '../../types';
import { STOP, type DemoRun } from '../choreo.svelte';
import { buildSeedExpense, makeMember, type ScenarioState } from '../demoStore.svelte';
import type { DemoStage, ScenarioDef } from './index';

/** Who had each line of `DINNER_RECEIPT`, in order. Calamari was shared. */
const CLAIMS = ['m-you', 'm-maya', 'm-theo', 'all'] as const;
/** The camera's light sweep, plus the items sheet sliding up and a moment to read it. */
const READ_RECEIPT_MS = 1800;

function seed(): ScenarioState {
  const groupId = 'p3j3';
  const createdAt = '2026-05-15T18:00:00Z';
  const members: GroupMember[] = [
    makeMember('m-you', groupId, 'You', 'owner', 'venmo', '@you', createdAt),
    makeMember('m-maya', groupId, 'Maya', 'member', 'venmo', '@maya-chen', createdAt),
    makeMember('m-theo', groupId, 'Theo', 'member', 'cashapp', '$theo-r', createdAt),
  ];
  const memberMap = new Map(members.map((m) => [m.id, m]));
  const allMemberIds = members.map((m) => m.id);

  // Past Fridays, newest first. Every one is split equally between all three.
  const past: Array<[id: string, title: string, date: string, payerId: string, amountMinor: number]> = [
    ['exp-dinner-1', 'Thai place', '2026-06-05', 'm-maya', 7200],
    ['exp-dinner-2', 'Ramen bar', '2026-05-29', 'm-you', 6300],
    ['exp-dinner-3', 'Pizza night', '2026-05-22', 'm-theo', 4500],
    ['exp-dinner-4', 'Dumplings', '2026-05-15', 'm-maya', 5400],
  ];
  const expenses = past.map(([id, title, date, payerId, amountMinor]) =>
    buildSeedExpense({
      id,
      groupId,
      title,
      date,
      createdAt: `${date}T21:30:00Z`,
      payerId,
      currency: 'USD',
      amountMinor,
      splitType: 'equal',
      memberMap,
      allMemberIds,
    }),
  );

  const group: Group = {
    id: groupId,
    name: 'Friday dinners',
    default_currency: 'USD',
    available_currencies: ['USD'],
    default_split_type: 'equal',
    created_by: 'u-demo-m-you',
    created_at: createdAt,
    members,
  };

  return {
    scenarioId: 'dinner',
    emoji: '🍝',
    mapScene: 'dinner',
    clock: '8:15',
    today: '2026-06-12',
    defaultExpenseDate: '2026-06-12',
    quickAddInitialCurrency: 'USD',
    group,
    members,
    expenses,
    settlements: [],
  };
}

/**
 * Scan the sample receipt, tap who had each item, then rest on People: You $39.00, Maya $33.80, Theo $31.20.
 * Every tap is a real click on the real `ExpenseItems`, so the totals update as they do in the app.
 */
async function script(run: DemoRun, stage: DemoStage): Promise<void> {
  await run.tap('bar-scan', { then: () => stage.openScan(), after: 500 });
  await run.tap('cam-shutter', { after: 0 });
  await run.wait(READ_RECEIPT_MS);

  const receiptId = stage.store.lastAddedExpenseId;
  const items = receiptId ? stage.store.itemizedDetail(receiptId)?.items : undefined;
  if (!items) throw STOP;
  for (const [i, who] of CLAIMS.entries()) {
    const row = run.find(`ei-item-${items[i].id}`);
    const button = row.querySelector<HTMLElement>(`[data-demo="ei-claim-${who}"]`);
    if (!button) throw STOP;
    await run.tap(button, { after: 250 });
  }

  await run.wait(300);
  await run.scrollTo(run.find('ei-people'));
  await run.wait(1400);
}

export const dinner = {
  id: 'dinner' as const,
  label: 'Friday dinner',
  shortLabel: 'Dinner',
  seed,
  script,
} satisfies ScenarioDef;
