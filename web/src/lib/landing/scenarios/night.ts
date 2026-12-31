/** Night out: skip whoever wasn't there. Script and storyboard: kata `8s27`, `aqfk`. */
import type { Group, GroupMember } from '../../types';
import { buildSeedExpense, makeMember, type ScenarioState } from '../demoStore.svelte';
import type { ScenarioDef } from './index';

function seed(): ScenarioState {
  const groupId = 'mb1x';
  const createdAt = '2026-06-12T20:00:00Z';
  // Julian is the one holding the phone. The split editor lists people in this order, so Sandi is the last row.
  const members: GroupMember[] = [
    makeMember('m-julian', groupId, 'Julian', 'owner', 'venmo', '@julian', createdAt),
    makeMember('m-joe', groupId, 'Joe', 'member', 'cashapp', '$joe-b', createdAt),
    makeMember('m-jay', groupId, 'Jay', 'member', 'venmo', '@jay-k', createdAt),
    makeMember('m-eric', groupId, 'Eric', 'member', 'venmo', '@eric-l', createdAt),
    makeMember('m-sal', groupId, 'Sal', 'member', 'zelle', 'sal@example.com', createdAt),
    makeMember('m-sandi', groupId, 'Sandi', 'member', 'cashapp', '$sandi-r', createdAt),
  ];
  const memberMap = new Map(members.map((m) => [m.id, m]));
  const allMemberIds = members.map((m) => m.id);

  // Newest first. The ride has no split for Julian at all, so its row reads "You weren’t in this split":
  // that is how the viewer learns Sandi has gone home before the script starts.
  const rows: Array<[id: string, title: string, time: string, payerId: string, amountMinor: number, only?: string[]]> = [
    ['exp-night-1', 'Sandi’s ride home', '23:55', 'm-joe', 1900, ['m-sandi']],
    ['exp-night-2', 'Jazz club cover', '22:15', 'm-joe', 12000],
    ['exp-night-3', 'Round of cocktails', '21:30', 'm-sandi', 10800],
    ['exp-night-4', 'Oysters & fries', '20:40', 'm-jay', 8400],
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
    created_by: 'u-demo-m-julian',
    created_at: createdAt,
    members,
  };

  return {
    scenarioId: 'night',
    emoji: '🍸',
    mapScene: 'night',
    currentMemberId: 'm-julian',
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
  // Add a nightcap Joe paid for, and take Sandi out of the split: six at $15.00 become five at $18.00
  script: async (run, stage) => {
    await run.tap('bar-add', { then: () => stage.openAdd(), after: 250 });

    await run.tap('qa-title', { focus: true, after: 60 });
    await run.type('Nightcap', (title) => stage.composer.setDemoValues({ title }));

    await run.tap('qa-amount', { focus: true, after: 60 });
    await run.type('90', (amount) => stage.composer.setDemoValues({ amount, currency: 'USD' }), 80);

    // The real payer list, then the real split panel
    await run.tap('qa-payer', { after: 250 });
    await run.tap('qa-payer-m-joe', { after: 300 });
    // Hold on each split long enough to see $15.00 become $18.00: that change is the whole story
    await run.tap('qa-split', { after: 1100 });
    await run.tap('split-member-m-sandi', { after: 1700 });

    await run.tap('qa-submit', {
      then: async () => {
        await stage.composer.submitDemo();
        stage.scrollListTop();
      },
      after: 900,
    });
  },
} satisfies ScenarioDef;
