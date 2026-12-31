/** Tokyo trip: pay in yen, settle the whole trip with one dollar payment. Script and storyboard: kata `v01j`. */
import type { Group, GroupMember } from '../../types';
import { buildSeedExpense, makeMember, type ScenarioState, type StoredExpense } from '../demoStore.svelte';
import { playAddThenBalances, type ScenarioDef } from './index';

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

  const expenses: StoredExpense[] = [
    buildSeedExpense({
      id: 'exp-tokyo-1',
      groupId,
      title: 'Karaoke in Shibuya',
      date: '2026-03-14',
      createdAt: '2026-03-14T22:15:00Z',
      payerId: 'm-sora',
      currency: 'JPY',
      amountMinor: 9600,
      splitType: 'equal',
      memberMap,
      allMemberIds: allIds,
    }),
    buildSeedExpense({
      id: 'exp-tokyo-2',
      groupId,
      title: 'Omakase in Ginza',
      date: '2026-03-14',
      createdAt: '2026-03-14T19:30:00Z',
      payerId: 'm-maya',
      currency: 'JPY',
      amountMinor: 88000,
      splitType: 'exact',
      memberMap,
      allMemberIds: allIds,
      exactShares: { 'm-you': 24000, 'm-maya': 24000, 'm-kenji': 20000, 'm-sora': 20000 },
    }),
    buildSeedExpense({
      id: 'exp-tokyo-3',
      groupId,
      title: 'teamLab & Airport Express',
      date: '2026-03-13',
      createdAt: '2026-03-13T16:00:00Z',
      payerId: 'm-maya',
      currency: 'USD',
      amountMinor: 16000,
      splitType: 'equal',
      memberMap,
      allMemberIds: allIds,
    }),
    buildSeedExpense({
      id: 'exp-tokyo-4',
      groupId,
      title: 'Izakaya in Golden Gai',
      date: '2026-03-13',
      createdAt: '2026-03-13T13:45:00Z',
      payerId: 'm-kenji',
      currency: 'JPY',
      amountMinor: 23650,
      splitType: 'equal',
      memberMap,
      allMemberIds: allIds,
    }),
    buildSeedExpense({
      id: 'exp-tokyo-5',
      groupId,
      title: 'Ryokan in Hakone',
      date: '2026-03-12',
      createdAt: '2026-03-12T18:20:00Z',
      payerId: 'm-maya',
      currency: 'CAD',
      amountMinor: 42000,
      splitType: 'equal',
      memberMap,
      allMemberIds: allIds,
    }),
    buildSeedExpense({
      id: 'exp-tokyo-6',
      groupId,
      title: 'Suica top-ups',
      date: '2026-03-12',
      createdAt: '2026-03-12T10:05:00Z',
      payerId: 'm-you',
      currency: 'JPY',
      amountMinor: 12000,
      splitType: 'equal',
      memberMap,
      allMemberIds: allIds,
    }),
    buildSeedExpense({
      id: 'exp-tokyo-7',
      groupId,
      title: '7-Eleven snack run',
      date: '2026-03-11',
      createdAt: '2026-03-11T21:10:00Z',
      payerId: 'm-kenji',
      currency: 'JPY',
      amountMinor: 2140,
      splitType: 'equal',
      memberMap,
      allMemberIds: allIds,
      participantIds: ['m-you', 'm-kenji', 'm-sora'],
    }),
    buildSeedExpense({
      id: 'exp-tokyo-8',
      groupId,
      title: 'Hotel in Shinjuku',
      date: '2026-03-11',
      createdAt: '2026-03-11T15:00:00Z',
      payerId: 'm-maya',
      currency: 'JPY',
      amountMinor: 148000,
      splitType: 'equal',
      memberMap,
      allMemberIds: allIds,
    }),
  ];

  const group: Group = {
    id: groupId,
    name: 'Tokyo Trip',
    default_currency: 'USD',
    available_currencies: ['JPY', 'USD', 'CAD'],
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

export const tokyo = {
  id: 'tokyo' as const,
  label: 'Tokyo trip',
  shortLabel: 'Tokyo',
  seed,
  // Placeholder until v01j: today's script
  script: (run, stage) =>
    playAddThenBalances(run, stage, { title: 'Ramen in Ebisu', amount: '6400', currency: 'JPY' }),
} satisfies ScenarioDef;
