/** Tokyo trip: pay in yen, settle the whole trip with one dollar payment. Script and storyboard: kata `v01j`. */
import type { Group, GroupMember } from '../../types';
import type { DemoRun } from '../choreo.svelte';
import { buildSeedExpense, makeMember, type ScenarioState } from '../demoStore.svelte';
import type { DemoStage, ScenarioDef } from './index';

function seed(): ScenarioState {
  const groupId = 'vhnk';
  const createdAt = '2026-03-11T09:00:00Z';
  const members: GroupMember[] = [
    makeMember('m-you', groupId, 'You', 'owner', 'venmo', '@you', createdAt),
    makeMember('m-maya', groupId, 'Maya', 'member', 'venmo', '@maya-chen', createdAt),
    makeMember('m-kenji', groupId, 'Kenji', 'member', 'zelle', 'kenji@example.com', createdAt),
    makeMember('m-sora', groupId, 'Sora', 'member', 'cashapp', '$sora-k', createdAt),
  ];
  const memberMap = new Map(members.map((m) => [m.id, m]));
  const allIds = members.map((m) => m.id);

  // Every expense is tracked in USD, so the whole trip settles in one dollar payment. All split equally.
  const past: Array<[id: string, title: string, date: string, time: string, payerId: string, amountMinor: number]> = [
    ['exp-tokyo-1', 'Karaoke in Shibuya', '2026-03-14', '22:15', 'm-sora', 6400],
    ['exp-tokyo-2', 'Omakase in Ginza', '2026-03-14', '19:30', 'm-kenji', 48000],
    ['exp-tokyo-3', 'teamLab tickets', '2026-03-13', '16:00', 'm-sora', 16000],
    ['exp-tokyo-4', 'Suica top-ups', '2026-03-12', '10:05', 'm-you', 8000],
    ['exp-tokyo-5', 'Hotel in Shinjuku', '2026-03-11', '15:00', 'm-maya', 92000],
  ];
  const expenses = past.map(([id, title, date, time, payerId, amountMinor]) =>
    buildSeedExpense({
      id,
      groupId,
      title,
      date,
      createdAt: `${date}T${time}:00Z`,
      payerId,
      currency: 'USD',
      amountMinor,
      splitType: 'equal',
      memberMap,
      allMemberIds: allIds,
    }),
  );

  const group: Group = {
    id: groupId,
    name: 'Tokyo Trip',
    default_currency: 'USD',
    available_currencies: ['JPY', 'USD'],
    default_split_type: 'equal',
    created_by: 'u-demo-m-you',
    created_at: createdAt,
    members,
  };

  return {
    scenarioId: 'tokyo',
    emoji: '🗼',
    mapScene: 'tokyo',
    clock: '9:41',
    today: '2026-03-14',
    defaultExpenseDate: '2026-03-14',
    quickAddInitialCurrency: 'JPY',
    group,
    members,
    expenses,
    settlements: [],
  };
}

/**
 * Add ramen in yen, convert it to dollars with the fixed demo rate, then settle the whole trip in one payment:
 * ¥6,400 -> $42.72 ("You lent $32.04"), you owe Maya $313.96 and nobody else, Record payment, you're square.
 */
async function script(run: DemoRun, stage: DemoStage): Promise<void> {
  const you = stage.store.currentMemberId;

  await run.tap('bar-add', { then: () => stage.openAdd(), after: 280 });

  await run.tap('qa-title', { focus: true, after: 60 });
  await run.type('Ramen in Ebisu', (title) => stage.composer.setDemoValues({ title }), 46);

  await run.tap('qa-amount', { focus: true, after: 60 });
  await run.type('6400', (amount) => stage.composer.setDemoValues({ amount, currency: 'JPY' }), 80);
  await run.wait(200);

  // The real "Settle in USD?" button: it fills in $42.72 from the store's fixed rate
  await run.tap('qa-fx', { after: 700 });

  await run.tap('qa-submit', {
    then: async () => {
      await stage.composer.submitDemo();
      stage.scrollListTop();
    },
    after: 1300,
  });

  await run.tap('bar-balances', { then: () => stage.openBalances(), after: 700 });
  await run.tap(`bp-member-${you}`, { after: 900 });

  // The real Settle and Record payment buttons, writing to the in-memory store
  await run.tap('bp-settle-m-maya', { after: 800 });
  await run.tap('settle-submit', { after: 900 });
}

export const tokyo = {
  id: 'tokyo' as const,
  label: 'Tokyo trip',
  shortLabel: 'Tokyo',
  seed,
  script,
} satisfies ScenarioDef;
