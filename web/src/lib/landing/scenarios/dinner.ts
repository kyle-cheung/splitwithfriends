/** Friday dinner: scan one receipt and everyone pays for what they ate. Script and storyboard: kata `p3j3`, `aqfk`. */
import type { Group, GroupMember } from '../../types';
import { STOP, type DemoRun, type TapOptions } from '../choreo.svelte';
import { makeMember, type ScenarioState } from '../demoStore.svelte';
import type { DemoStage, ScenarioDef } from './index';

/**
 * Who had each dish on `DINNER_RECEIPT`, by its name on the receipt, in the order the script taps them: one person,
 * two, everyone with one tap on `All`, then `All` minus Kat on the pitcher.
 */
const CLAIMS: ReadonlyArray<[item: string, taps: ReadonlyArray<string>]> = [
  ['Rigatoni', ['ei-claim-m-you']],
  ['Margherita pizza', ['ei-claim-m-carol', 'ei-claim-m-kat']],
  ['Caesar salad', ['ei-claim-all']],
  ['Sangria pitcher', ['ei-claim-all', 'ei-claim-m-kat']],
];
/** The camera's 1050ms light sweep, plus the items sheet's 260ms slide-up and a beat to read it before measuring coordinates. */
const READ_RECEIPT_MS = 1500;
/** A short glide and beat between taps on the same row, then a slightly longer beat before the next item. */
const CLAIM_GLIDE_MS = 260;
const CLAIM_BEAT_MS = 120;
const ITEM_BEAT_MS = 160;

function seed(): ScenarioState {
  const groupId = 'p3j3';
  const createdAt = '2026-05-15T18:00:00Z';
  const members: GroupMember[] = [
    makeMember('m-you', groupId, 'You', 'owner', 'venmo', '@you', createdAt),
    makeMember('m-carol', groupId, 'Carol', 'member', 'venmo', '@carol-n', createdAt),
    makeMember('m-bahja', groupId, 'Bahja', 'member', 'cashapp', '$bahja', createdAt),
    makeMember('m-kat', groupId, 'Kat', 'member', 'zelle', 'kat@example.com', createdAt),
  ];

  const group: Group = {
    id: groupId,
    name: 'Friday dinner',
    default_currency: 'USD',
    available_currencies: ['USD'],
    default_split_type: 'equal',
    status: 'active',
    last_activity_at: createdAt,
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

async function claim(run: DemoRun, row: HTMLElement, hook: string, options: TapOptions): Promise<void> {
  const button = row.querySelector<HTMLElement>(`[data-demo="${hook}"]`);
  if (!button) throw STOP;
  await run.tap(button, options);
}

/**
 * Scan the sample receipt, tap who had each dish, then Add expense: You $45.50, Carol $32.50, Bahja $16.90,
 * Kat $22.10, and "You lent $71.50". Balances shows who owes you.
 * Every tap is a real click on the real `ExpenseItems`, so the totals update as they do in the app.
 */
async function script(run: DemoRun, stage: DemoStage): Promise<void> {
  await run.tap('bar-scan', { then: () => stage.openScan(), after: 360 });
  await run.tap('cam-shutter', { after: 0 });
  await run.wait(READ_RECEIPT_MS);

  const sheet = run.find('ei-finalize').closest<HTMLElement>('[role="dialog"]');
  if (!sheet) throw STOP;
  let first = true;
  for (const [item, hooks] of CLAIMS) {
    const row = itemRow(sheet, item);
    for (const [i, hook] of hooks.entries()) {
      // The first tap glides in at the normal pace, which leaves the items a moment to be read
      await claim(run, row, hook, {
        glide: first ? undefined : CLAIM_GLIDE_MS,
        after: i === hooks.length - 1 ? ITEM_BEAT_MS : CLAIM_BEAT_MS,
      });
      first = false;
    }
  }

  // A beat on everyone's live total, then commit the receipt to the list
  await run.scrollTo(run.find('ei-people'));
  await run.wait(550);
  await run.tap('ei-finalize', { after: 1200 });
  stage.scrollListTop();

  await run.tap('bar-balances', { then: () => stage.openBalances(), after: 450 });
  await run.tap(`bp-member-${stage.store.currentMemberId}`, { after: 1900 });
}

export const dinner = {
  id: 'dinner' as const,
  label: 'Friday dinner',
  shortLabel: 'Dinner',
  seed,
  script,
} satisfies ScenarioDef;
