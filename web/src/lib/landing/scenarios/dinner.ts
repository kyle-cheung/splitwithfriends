/** Friday dinner: scan one receipt and everyone pays for what they ate. Script and storyboard: kata `p3j3`, `aqfk`. */
import type { Group, GroupMember } from '../../types';
import { STOP, type DemoRun } from '../choreo.svelte';
import { makeMember, type ScenarioState } from '../demoStore.svelte';
import type { DemoStage, ScenarioDef } from './index';

/** Who had each dish on `DINNER_RECEIPT`, by its name on the receipt. */
const DISHES: ReadonlyArray<[item: string, memberId: string]> = [
  ['Rigatoni', 'm-you'],
  ['Margherita pizza', 'm-carol'],
  ['Caesar salad', 'm-bajha'],
  ['Truffle gnocchi', 'm-kat'],
];
/** Kat skipped the beer, so three people share the pitcher at $8.00 each. */
const PITCHER = 'Kölsch pitcher';
const PITCHER_DRINKERS = ['m-you', 'm-carol', 'm-bajha'] as const;
/** The camera's light sweep, plus the items sheet sliding up and a moment to read it. */
const READ_RECEIPT_MS = 1500;
const CLAIM_BEAT_MS = 260;

function seed(): ScenarioState {
  const groupId = 'p3j3';
  const createdAt = '2026-05-15T18:00:00Z';
  const members: GroupMember[] = [
    makeMember('m-you', groupId, 'You', 'owner', 'venmo', '@you', createdAt),
    makeMember('m-carol', groupId, 'Carol', 'member', 'venmo', '@carol-n', createdAt),
    makeMember('m-bajha', groupId, 'Bajha', 'member', 'cashapp', '$bajha', createdAt),
    makeMember('m-kat', groupId, 'Kat', 'member', 'zelle', 'kat@example.com', createdAt),
  ];

  const group: Group = {
    id: groupId,
    name: 'Friday dinner',
    default_currency: 'USD',
    available_currencies: ['USD'],
    default_split_type: 'equal',
    created_by: 'u-demo-m-you',
    created_at: createdAt,
    members,
  };

  // No past dinners: the one receipt the script scans is the whole story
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
    expenses: [],
    settlements: [],
  };
}

/** The items sheet's row for one dish. A missing one ends the run. */
function itemRow(sheet: HTMLElement, name: string): HTMLElement {
  const row = [...sheet.querySelectorAll<HTMLElement>('[data-demo^="ei-item-"]')].find((el) =>
    el.textContent?.includes(name),
  );
  if (!row) throw STOP;
  return row;
}

async function claim(run: DemoRun, row: HTMLElement, memberId: string, after: number): Promise<void> {
  const button = row.querySelector<HTMLElement>(`[data-demo="ei-claim-${memberId}"]`);
  if (!button) throw STOP;
  await run.tap(button, { after });
}

/**
 * Scan the sample receipt, tap who had each dish, share the pitcher between three, then Add expense:
 * You $37.70, Carol $35.10, Bajha $31.20, Kat $26.00, and "You lent $92.30". Balances shows who owes you.
 * Every tap is a real click on the real `ExpenseItems`, so the totals update as they do in the app.
 */
async function script(run: DemoRun, stage: DemoStage): Promise<void> {
  await run.tap('bar-scan', { then: () => stage.openScan(), after: 360 });
  await run.tap('cam-shutter', { after: 0 });
  await run.wait(READ_RECEIPT_MS);

  const sheet = run.find('ei-finalize').closest<HTMLElement>('[role="dialog"]');
  if (!sheet) throw STOP;
  for (const [item, memberId] of DISHES) {
    await claim(run, itemRow(sheet, item), memberId, CLAIM_BEAT_MS);
  }
  const pitcher = itemRow(sheet, PITCHER);
  for (const memberId of PITCHER_DRINKERS) {
    await claim(run, pitcher, memberId, 220);
  }

  // A beat on everyone's live total, then commit the receipt to the list
  await run.scrollTo(run.find('ei-people'));
  await run.wait(900);
  await run.tap('ei-finalize', { after: 1600 });
  stage.scrollListTop();

  await run.tap('bar-balances', { then: () => stage.openBalances(), after: 600 });
  await run.tap(`bp-member-${stage.store.currentMemberId}`, { after: 2200 });
}

export const dinner = {
  id: 'dinner' as const,
  label: 'Friday dinner',
  shortLabel: 'Dinner',
  seed,
  script,
} satisfies ScenarioDef;
