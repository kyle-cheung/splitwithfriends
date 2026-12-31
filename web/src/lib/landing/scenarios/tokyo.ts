/** Tokyo trip: pay in yen, settle your share of the trip with one dollar payment. Script and storyboard: kata `v01j`, `aqfk`. */
import type { Group, GroupMember } from '../../types';
import type { DemoRun } from '../choreo.svelte';
import { buildSeedExpense, makeMember, type ScenarioState } from '../demoStore.svelte';
import type { DemoStage, ScenarioDef } from './index';

function seed(): ScenarioState {
  const groupId = 'vhnk';
  const createdAt = '2026-03-11T09:00:00Z';
  const members: GroupMember[] = [
    makeMember('m-you', groupId, 'You', 'owner', 'venmo', '@you', createdAt),
    makeMember('m-jacq', groupId, 'Jacq', 'member', 'venmo', '@jacq', createdAt),
    makeMember('m-joe', groupId, 'Joe', 'member', 'cashapp', '$joe-b', createdAt),
    makeMember('m-kat', groupId, 'Kat', 'member', 'zelle', 'kat@example.com', createdAt),
    makeMember('m-eric', groupId, 'Eric', 'member', 'venmo', '@eric-l', createdAt),
    makeMember('m-tye', groupId, 'Tye', 'member', 'cashapp', '$tye-w', createdAt),
  ];
  const memberMap = new Map(members.map((m) => [m.id, m]));
  const allIds = members.map((m) => m.id);

  // Every expense is tracked in USD, so the whole trip settles in dollars. All split equally six ways, newest first.
  // Nets: Jacq +$1,210.00, Joe +$10.00, Kat -$110.00, Eric -$290.00, Tye -$350.00, You -$470.00.
  const past: Array<[id: string, title: string, date: string, time: string, payerId: string, amountMinor: number]> = [
    ['exp-tokyo-1', 'Narita Express', '2026-03-14', '18:10', 'm-tye', 12000],
    ['exp-tokyo-2', 'teamLab tickets', '2026-03-13', '16:00', 'm-eric', 18000],
    ['exp-tokyo-3', 'Sushi counter in Ginza', '2026-03-12', '19:30', 'm-kat', 36000],
    ['exp-tokyo-4', 'Shinkansen to Kyoto', '2026-03-12', '08:40', 'm-joe', 48000],
    ['exp-tokyo-5', 'Shibuya hotel', '2026-03-11', '15:00', 'm-jacq', 168000],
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
    status: 'active',
    last_activity_at: createdAt,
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
 * Add ramen in yen, convert it to dollars with the fixed demo rate, then settle your share of the trip in one payment:
 * ¥9,600 -> $64.08 ("You lent $53.40"), you owe Jacq $416.60 and nobody else, Record settlement, you're square.
 */
async function script(run: DemoRun, stage: DemoStage): Promise<void> {
  const you = stage.store.currentMemberId;

  await run.tap('bar-add', { then: () => stage.openAdd(), after: 280 });

  await run.tap('qa-title', { focus: true, after: 60 });
  await run.type('Ramen in Ebisu', (title) => stage.composer.setDemoValues({ title }), 46);

  await run.tap('qa-amount', { focus: true, after: 60 });
  await run.type('9600', (amount) => stage.composer.setDemoValues({ amount, currency: 'JPY' }), 80);
  await run.wait(200);

  // The real "Settle in USD?" button: it fills in $64.08 from the store's fixed rate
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
  await run.tap('bp-settle-m-jacq', { after: 800 });
  await run.tap('settle-submit', { after: 900 });
}

export const tokyo = {
  id: 'tokyo' as const,
  label: 'Tokyo trip',
  shortLabel: 'Tokyo',
  seed,
  script,
} satisfies ScenarioDef;
