/** Friday dinner: everyone pays for what they ate. Script and storyboard: kata `p3j3`. */
import type { Group, GroupMember } from '../../types';
import { buildSeedExpense, makeMember, type ScenarioState } from '../demoStore.svelte';
import { playAddThenBalances, type ScenarioDef } from './index';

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

export const dinner = {
  id: 'dinner' as const,
  label: 'Friday dinner',
  shortLabel: 'Dinner',
  seed,
  // Placeholder until p3j3 adds the receipt scan and item claims
  script: (run, stage) =>
    playAddThenBalances(run, stage, { title: 'Trattoria Rosa', amount: '104.00', currency: 'USD' }),
} satisfies ScenarioDef;
