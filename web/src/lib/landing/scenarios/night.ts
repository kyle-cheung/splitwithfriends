/** Night out: skip whoever wasn't there. Script and storyboard: kata `8s27`. */
import type { Group, GroupMember, Settlement } from '../../types';
import { buildSeedExpense, makeMember, type ScenarioState, type StoredExpense } from '../demoStore.svelte';
import { playAddThenBalances, type ScenarioDef } from './index';

function seed(): ScenarioState {
  const groupId = 'mb1x';
  const createdAt = '2026-06-12T20:00:00Z';
  const members: GroupMember[] = [
    makeMember('m-you', groupId, 'You', 'owner', 'venmo', '@you', createdAt),
    makeMember('m-alex', groupId, 'Alex', 'member', 'venmo', '@alex-rivera', createdAt),
    makeMember('m-priya', groupId, 'Priya', 'member', 'venmo', '@priya-patel', createdAt),
    makeMember('m-devon', groupId, 'Devon', 'member', 'cashapp', '$devon-m', createdAt),
  ];
  const memberMap = new Map(members.map((m) => [m.id, m]));
  const allIds = members.map((m) => m.id);

  const jazzExpense = buildSeedExpense({
    id: 'exp-night-3',
    groupId,
    title: 'Jazz club cover',
    date: '2026-06-12',
    createdAt: '2026-06-12T22:15:00Z',
    payerId: 'm-devon',
    currency: 'USD',
    amountMinor: 8000,
    splitType: 'exact',
    memberMap,
    allMemberIds: allIds,
    exactShares: { 'm-you': 2500, 'm-alex': 2500, 'm-priya': 1500, 'm-devon': 1500 },
  });

  const settlements: Settlement[] = [
    {
      id: 'stl-night-1',
      group_id: groupId,
      from_member_id: 'm-you',
      to_member_id: 'm-devon',
      currency: 'USD',
      amount_minor: 2500,
      expense_id: 'exp-night-3',
      payment_method: 'cashapp',
      note: 'Jazz club cover',
      created_by: 'u-demo-m-you',
      created_at: '2026-06-12T22:45:00Z',
      voided_at: null,
    },
  ];

  const expenses: StoredExpense[] = [
    buildSeedExpense({
      id: 'exp-night-1',
      groupId,
      title: 'Uber home',
      date: '2026-06-12',
      createdAt: '2026-06-12T23:55:00Z',
      payerId: 'm-priya',
      currency: 'USD',
      amountMinor: 3860,
      splitType: 'equal',
      memberMap,
      allMemberIds: allIds,
      participantIds: ['m-you', 'm-priya', 'm-devon'],
    }),
    buildSeedExpense({
      id: 'exp-night-2',
      groupId,
      title: 'Late-night ramen',
      date: '2026-06-12',
      createdAt: '2026-06-12T23:15:00Z',
      payerId: 'm-you',
      currency: 'USD',
      amountMinor: 7450,
      splitType: 'percentage',
      memberMap,
      allMemberIds: allIds,
      bpsShares: { 'm-you': 3000, 'm-alex': 3000, 'm-priya': 2000, 'm-devon': 2000 },
    }),
    jazzExpense,
    buildSeedExpense({
      id: 'exp-night-4',
      groupId,
      title: 'Oysters & fries',
      date: '2026-06-12',
      createdAt: '2026-06-12T21:10:00Z',
      payerId: 'm-priya',
      currency: 'USD',
      amountMinor: 6725,
      splitType: 'equal',
      memberMap,
      allMemberIds: allIds,
    }),
    buildSeedExpense({
      id: 'exp-night-5',
      groupId,
      title: 'Round of cocktails',
      date: '2026-06-12',
      createdAt: '2026-06-12T20:40:00Z',
      payerId: 'm-alex',
      currency: 'USD',
      amountMinor: 9200,
      splitType: 'equal',
      memberMap,
      allMemberIds: allIds,
    }),
  ];

  const group: Group = {
    id: groupId,
    name: 'Night Out Downtown',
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
    settlements,
  };
}

export const night = {
  id: 'night' as const,
  label: 'Night out',
  shortLabel: 'Night out',
  seed,
  // Placeholder until 8s27: today's script
  script: (run, stage) =>
    playAddThenBalances(run, stage, {
      title: 'Nightcap',
      amount: '64.00',
      currency: 'USD',
      paidByMemberId: 'm-devon',
    }),
} satisfies ScenarioDef;
