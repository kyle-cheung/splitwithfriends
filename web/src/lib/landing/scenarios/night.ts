/** Night out: skip whoever wasn't there. Script and storyboard: kata `8s27`. */
import type { Group, GroupMember } from '../../types';
import { buildSeedExpense, makeMember, type ScenarioState } from '../demoStore.svelte';
import type { ScenarioDef } from './index';

function seed(): ScenarioState {
  const groupId = 'mb1x';
  const createdAt = '2026-06-12T20:00:00Z';
  // The split editor lists people in this order, so Alex is the last row
  const members: GroupMember[] = [
    makeMember('m-you', groupId, 'You', 'owner', 'venmo', '@you', createdAt),
    makeMember('m-devon', groupId, 'Devon', 'member', 'cashapp', '$devon-m', createdAt),
    makeMember('m-priya', groupId, 'Priya', 'member', 'venmo', '@priya-patel', createdAt),
    makeMember('m-alex', groupId, 'Alex', 'member', 'venmo', '@alex-rivera', createdAt),
  ];
  const memberMap = new Map(members.map((m) => [m.id, m]));
  const allMemberIds = members.map((m) => m.id);

  // Newest first. The ride has no split for You at all, so its row reads "You weren’t in this split":
  // that is how the viewer learns Alex has gone home before the script starts.
  const rows: Array<[id: string, title: string, time: string, payerId: string, amountMinor: number, only?: string[]]> = [
    ['exp-night-1', 'Alex’s ride home', '23:55', 'm-devon', 1900, ['m-alex']],
    ['exp-night-2', 'Jazz club cover', '22:15', 'm-devon', 8000],
    ['exp-night-3', 'Round of cocktails', '21:30', 'm-alex', 9200],
    ['exp-night-4', 'Oysters & fries', '20:40', 'm-priya', 6800],
  ];
  const expenses = rows.map(([id, title, time, payerId, amountMinor, only]) =>
    buildSeedExpense({
      id,
      groupId,
      title,
      date: '2026-06-12',
      createdAt: `2026-06-12T${time}:00Z`,
      payerId,
      currency: 'USD',
      amountMinor,
      splitType: 'equal',
      memberMap,
      allMemberIds,
      participantIds: only,
    }),
  );

  const group: Group = {
    id: groupId,
    name: 'Night Out',
    default_currency: 'USD',
    available_currencies: ['USD'],
    default_split_type: 'equal',
    created_by: 'u-demo-m-you',
    created_at: createdAt,
    members,
  };

  return {
    scenarioId: 'night',
    emoji: '🍸',
    mapScene: 'night',
    clock: '1:24',
    today: '2026-06-12',
    defaultExpenseDate: '2026-06-12',
    quickAddInitialCurrency: 'USD',
    group,
    members,
    expenses,
    settlements: [],
  };
}

export const night = {
  id: 'night' as const,
  label: 'Night out',
  shortLabel: 'Night out',
  seed,
  // Add a nightcap Devon paid for, and take Alex out of the split: four at $16.50 become three at $22.00
  script: async (run, stage) => {
    await run.tap('bar-add', { then: () => stage.openAdd(), after: 250 });

    await run.tap('qa-title', { focus: true, after: 60 });
    await run.type('Nightcap', (title) => stage.composer.setDemoValues({ title }));

    await run.tap('qa-amount', { focus: true, after: 60 });
    await run.type('66.00', (amount) => stage.composer.setDemoValues({ amount, currency: 'USD' }), 56);

    // The real payer list, then the real split panel
    await run.tap('qa-payer', { after: 250 });
    await run.tap('qa-payer-m-devon', { after: 300 });
    // Hold on each split long enough to see $16.50 become $22.00: that change is the whole story
    await run.tap('qa-split', { after: 1200 });
    await run.tap('split-member-m-alex', { after: 1800 });

    await run.tap('qa-submit', {
      then: async () => {
        await stage.composer.submitDemo();
        stage.scrollListTop();
      },
      after: 900,
    });
  },
} satisfies ScenarioDef;
