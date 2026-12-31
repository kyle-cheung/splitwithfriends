/**
 * The landing demo's scenarios, in the order they play. Each file holds one scenario's seed data and its script.
 *
 * To add one: write `<id>.ts` exporting a `ScenarioDef`, then list it in `SCENARIOS`.
 */
import type { DemoRun } from '../choreo.svelte';
import type { LandingDemoStore, ScenarioSeed } from '../demoStore.svelte';
import { dinner } from './dinner';
import { night } from './night';
import { tokyo } from './tokyo';

/** The composer handle `QuickAddBar` exports. */
export interface QuickAddHandle {
  focusTitle: () => Promise<void>;
  openSheet: () => Promise<void>;
  clearDraft: () => void;
  setDemoValues: (values: {
    title?: string;
    amount?: string;
    currency?: string;
    paidByMemberId?: string;
  }) => void;
  submitDemo: () => Promise<void>;
}

/** What `PhoneDemo` lets a script open directly, for taps whose real click would move focus later. */
export interface DemoStage {
  readonly store: LandingDemoStore;
  readonly composer: QuickAddHandle;
  /** Opens the composer without focusing its title, so no keyboard opens. */
  openAdd(): Promise<void>;
  openBalances(): void;
  openScan(): void;
  scrollListTop(): void;
}

export interface ScenarioDef extends ScenarioSeed {
  readonly id: string;
  readonly label: string;
  /** For the switcher on narrow screens. */
  readonly shortLabel: string;
  /** The scripted taps, from the resting list to the result. `PhoneDemo` brings the fingertip in and out. */
  script: (run: DemoRun, stage: DemoStage) => Promise<void>;
}

export const SCENARIOS = [dinner, tokyo, night] as const satisfies readonly ScenarioDef[];
export type LandingScenarioId = (typeof SCENARIOS)[number]['id'];

export function scenarioById(id: string): ScenarioDef {
  return SCENARIOS.find((s) => s.id === id) ?? SCENARIOS[0];
}
