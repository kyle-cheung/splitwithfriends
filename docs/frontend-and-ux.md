# Frontend Architecture & UX Guide

The web client is a Svelte 5 SPA (runes mode, Vite 6, TypeScript) in `web/src/` following a **Linear Light** aesthetic: calm hairline borders, high density, tabular numerals, keyboard-first ergonomics, and zero clutter.

## State & Component Architecture

- **Global Runes Store (`web/src/lib/stores/app.svelte.ts`):**
  - Single `AppStore` class (`appState`) using `$state` fields (`user`, `authChecked`, `groups`, `activeGroupId`, `members`, `expenses`, `balances`, `settlements`, `rightPanelMode`, `inspectedExpenseId`, `selectedExpenseIds`, `focusedExpenseIndex`).
  - **Race-safe group switching:** `refreshActiveGroup()` increments a monotonic `refreshSeq` counter before firing parallel `Promise.all` fetches (`groups.get`, `members.list`, `expenses.list`, `balances.getGroup`, `settlements.list`). Stale responses whose `seq !== this.refreshSeq` or `activeGroupId` changed mid-flight are discarded.
  - **Mutation guards:** Expense update/delete and bulk operations reject while `loadingGroup === true` or if target expense IDs do not belong to `activeGroupId`.
  - **Undo toasts (`toast.svelte.ts`):** Deleting expenses, bulk deleting, recording settlements, and voiding settlements all surface actionable Undo toasts.
- **API Client (`web/src/lib/api/client.ts`):** Wraps `fetch` against `/api/v1` with `credentials: 'same-origin'`, automatically attaches `X-CSRF-Token` on mutating requests (captured from auth responses), supports `Idempotency-Key`, and parses structured `APIError` envelopes.
- **Props-driven Components (`web/src/lib/components/`):** `App.svelte` orchestrates routing (`/`, `/join/{token}`), modals, and global keyboard listeners, passing explicit props & callbacks down to child components so widgets stay decoupled and testable.

## Linear Light 3-Zone Workspace

Implemented in [`web/src/App.svelte`](../web/src/App.svelte):

1. **Quiet Left Sidebar (`Sidebar.svelte`, `236px` desktop):**
   - Brand header, Search/Command Palette trigger (`⌘K`), Groups list with deterministic color dots (`getGroupColor`), Create Group trigger (`G`), and bottom User Profile / Settings menu.
2. **Flat Center Sheet (`canvas`):**
   - `GroupHeader.svelte` (`56px` height): Group title, member avatars/count, group settings popover (currencies, default split, `simplify_debts`), Invite CTA (`I`), and mobile menu/balances triggers.
   - `QuickAddBar.svelte`: Inline 1-line expense composer (Title, Amount, Currency, Payer, `SplitPopover` for Equal / Exact / Percentage + member selection, optional manual FX settle override when `paid_currency != default_currency`).
   - `ExpenseTable.svelte`: Flat chronological table with checkbox multi-select, inline edits, and per-row quick-settle triggers. **No expense categories and no top KPI banner.**
   - `BulkActionBar.svelte`: Floating bottom action bar (`.bulk-float`, `--z-bulkbar: 40`) when `>= 1` rows are selected: bulk set currency, bulk set payer, split equally across all, bulk delete, clear selection.
3. **Dedicated Right Panel (`right-panel`, swaps cleanly in place):**
   - **Default (`rightPanelMode === 'balances'`, `284px`):** `BalancesPanel.svelte` — `Simplify Debts` toggle, per-currency suggested transfers with `Settle up` triggers, member net balances, and recent settlements with `Void` rollback.
   - **Inspecting (`rightPanelMode === 'inspector'`, `316px`):** `ExpenseInspector.svelte` — clicking any row or pressing `Enter` swaps the right panel into the live expense editor (fields, split breakdown, per-split settle buttons, linked settlement history, delete). Closing (`Esc`) returns to `BalancesPanel`.
   - **Hidden (`rightPanelMode === 'hidden'`, `0px`):** Toggled via `B`.

## Design Tokens (`web/src/styles/tokens.css` & `global.css`)

| Category | Key Tokens |
| :--- | :--- |
| **Surfaces** | `--bg-canvas: #ffffff`, `--bg-sidebar: #f7f8fa`, `--bg-subtle: #f3f4f6`, `--bg-hover: #eef0f3`, `--bg-selected: #eff6ff` |
| **Borders** | `--border-hairline: #e5e7eb`, `--border-subtle: #f0f1f3`, `--border-strong: #d1d5db`, `--border-selected: #dbeafe` |
| **Ink** | `--ink-primary: #111827`, `--ink-secondary: #4b5563`, `--ink-muted: #9ca3af`, `--action-primary: #111827`, `--focus-ring: #2563eb` |
| **Semantic Status** | Positive `--pos-ink: #059669` / `--pos-bg: #ecfdf5`, Negative `--neg-ink: #e11d48` / `--neg-bg: #fff1f2`, Warning `--warn-ink: #d97706` / `--warn-bg: #fffbeb` |
| **Typography** | `--font-sans` (`Inter`), `--font-mono` (`JetBrains Mono`), utility `.mono-num` (`font-variant-numeric: tabular-nums`) for all money & numbers |
| **Z-Index Scale** | `--z-sticky: 10`, `--z-bulkbar: 40`, `--z-modal: 80`, `--z-popover: 110`, `--z-toast: 130` (`--z-popover > --z-modal` so portaled pickers render above modals & mobile sheets) |

## Zero Native `<select>` Rule & `PopoverSelect.svelte`

**Never use native `<select>` elements anywhere in `web/src/`.** Always use [`PopoverSelect.svelte`](../web/src/lib/components/PopoverSelect.svelte):
- Portals its `.ps-menu` into `document.body` via Svelte 5 `{@attach portal}` with `position: fixed; z-index: var(--z-popover)` (`110`, strictly above `--z-modal: 80`) so it never gets clipped by `overflow: hidden` panels or rendered behind modal/mobile-sheet backdrops.
- Intercepts `Escape` in the capture phase while open (and `Modal.svelte` defers when `.ps-menu` / `.sp-popover` is open) so pressing `Escape` inside a modal closes only the popover and returns focus to its trigger without dismissing the parent modal.
- Collision engine (`updatePosition`) computes `spaceBelow` vs `spaceAbove`, automatically flips upward when tight, clamps horizontally within `8px` viewport margins, and repositions on resize/scroll.
- Supports `searchable` filtering, `compact` mode, color dots, badges, type-ahead, and full keyboard navigation (`↑`/`↓`, `Home`/`End`, `Enter`, `Esc`, `Tab`).
- **Currency pickers** (`QuickAddBar`, `ExpenseTable`, `ExpenseInspector`, `BulkActionBar`) must restrict options to `group.available_currencies` (falling back to `[group.default_currency]`).

## Placeholder Member Chip Input & Historical Backfill (`InviteModal`, `CreateGroupModal`, `JoinView`)

- **Inline Chip/Bubble Input:** Both `InviteModal.svelte` and `CreateGroupModal.svelte` use a Linear Light tag/chip box (`.chip-input-box` / `.friend-chip-box`) that wraps removable name pills inline with the text input and keeps focus continuously inside the field:
  - Typing `,` or `Shift+Enter` converts the current entry into a removable chip; pasting comma- or newline-separated lists splits on `/[,\r\n]+/`, trims, deduplicates case-insensitively, and converts all entries into chips.
  - `Backspace` on an empty input removes the last chip.
  - In `InviteModal`, `Enter` submits all queued chips plus any typed text via `appState.addMembers(...)` (single refresh + single summary toast), keeping the input `readonly` rather than `disabled` during the request and refocusing after completion for rapid consecutive entry.
- **Historical Expense Backfill Toggle:** When a group has eligible unsettled `"all group"` equal expenses (`backfill_eligible_expense_count > 0`), `InviteModal` renders a default-checked toggle (`Include in N existing "all group" equal expenses`) passed as `backfill_historical` to `POST /api/v1/groups/{id}/members`. Likewise, `JoinView` defaults its historical backfill checkbox to checked when `backfill_eligible_expense_count > 0` while allowing opt-out before joining.

## Payment Method Helper (`SettleModal.svelte`)

Supports 5 recorded methods: `etransfer` (Interac e-Transfer), `venmo`, `zelle`, `cashapp`, `cash`.
- Displays the recipient's saved `payment_method` + `payment_handle` with one-click copy buttons (plus memo copy for Interac e-Transfer).
- **Deep links:** Generates `venmo://paycharge?...` and `https://cash.app/$<tag>` links only after `sanitizePaymentHandle` validates the handle, and **only embeds the numeric amount when `currency === "USD"`** (for non-USD currencies, omits the amount and displays a conversion note).
- Automatically switches `mode` from `balance_total` to `partial` if the user edits the amount below the full suggested balance.

## Keyboard Shortcuts (`App.svelte` & `ShortcutsModal.svelte`)

Strictly natural **Arrow keys** (no `J`/`K`). Disabled automatically while typing in inputs or when any modal, popover (`.ps-menu`, `.sp-popover`, `.gh-popover`, `.qa-sheet-backdrop`), or mobile drawer is open.

| Key | Action |
| :--- | :--- |
| `↑` / `↓` | Move expense row focus |
| `Shift + ↑ / ↓` | Extend contiguous multi-select range |
| `Space` or `X` | Toggle checkbox selection on focused row |
| `⌘A` / `Ctrl+A` | Select all visible expenses |
| `Enter` | Inspect focused expense in right panel |
| `Esc` | Dismiss topmost modal/drawer → clear selection → return inspector to Balances |
| `C` | Focus Quick Add expense title (opens Quick Add bottom sheet on mobile) |
| `S` | Open Settle Modal for focused expense (prefers current user's unsettled share) |
| `Backspace` / `Delete` | Delete selected expenses or focused/inspected expense |
| `B` | Toggle right Balances panel |
| `G` | Open Create Group modal |
| `I` | Open Invite modal (in `CommandPalette`, copies invite link directly) |
| `⌘K` / `Ctrl+K` or `/` | Open `CommandPalette.svelte` |
| `?` | Toggle `ShortcutsModal.svelte` |

## Mobile Responsive Layout (`< 768px`)

- **Left Sidebar:** Collapses into a slide-out overlay drawer triggered from the header menu button (`44px` touch target).
- **Quick Add (`QuickAddBar.svelte`):** Collapses into a compact trigger bar opening a mobile bottom sheet (`.qa-sheet-backdrop`).
- **Right Panel (`BalancesPanel` / `ExpenseInspector`):** Transforms into a `86dvh` bottom sheet with drag handle (`.rp-sheet-handle`) and dimmed backdrop (`.rp-mobile-backdrop`).

## Reusing Components for the Upcoming Landing Page (`yhgb`)

The planned Interactive Marketing Landing Page (Kata epic `yhgb`) should live inside the same Svelte app (or share the exact CSS/component modules) so the interactive demo stays 1:1 with the real product:
- Reuse `web/src/styles/tokens.css` and `web/src/styles/global.css` directly for identical Linear Light styling, typography, `.mono-num`, `.btn`, and `<kbd>` styles.
- Reuse props-driven components — `QuickAddBar`, `ExpenseTable`, `BalancesPanel`, `ExpenseInspector`, `PopoverSelect`, `SplitPopover`, and `SettleModal` — backed by a local in-memory demo store (no auth required) implementing the same `CreateExpensePayload` / `GroupBalancesResponse` shapes from `web/src/lib/types.ts` and `web/src/lib/currency.ts`.
