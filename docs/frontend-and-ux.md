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
   - `QuickAddBar.svelte`: Inline 1-line expense composer (Title, snug left-aligned Amount paired with an integrated currency-symbol `PopoverSelect` prefix whose chevron collapses at rest and reveals on hover/focus with zero duplicate currency dropdown, crisp `--focus-ring` + elevation focus halo on `.qa-main-row:focus-within`, Payer, `SplitPopover` for Equal / Exact / Percentage + member selection, optional manual FX settle override when `paid_currency != default_currency`). Supports smart `Enter` progression on both desktop and the mobile sheet: pressing `Enter` in Title moves focus to Amount when Amount is empty/0, pressing `Enter` in Amount moves focus to Title when Title is empty, and pressing `Enter` with both filled submits immediately.
   - `ExpenseTable.svelte`: Flat chronological table with checkbox multi-select, full 5-field inline row editing (Title `E`, Date `D`, Paid by `P` via chevron-free circular initial avatar `PopoverSelect` trigger, Split `T` via anchored `SplitPopover` from a compact pill showing an internal emerald backfill dot, 1-char monospace mode badge `=`/`#`/`%`, and legible `19px` mini-avatar stack with `+N` overflow + instant portaled participant breakdown hover card `.et-split-hover-card`, Amount `A` via a unified inline capsule with hover-to-change currency symbol `PopoverSelect` prefix + exact `BigInt` `parseToMinor`), and per-row compact keycap-only `[S]` quick-settle triggers. **No expense categories and no top KPI banner.**
   - `BulkActionBar.svelte`: Floating bottom action bar (`.bulk-float`, `--z-bulkbar: 40`) when `>= 1` rows are selected: bulk set currency, bulk set payer, split equally across all, bulk delete, clear selection.
3. **Dedicated Right Panel (`right-panel`, swaps cleanly in place):**
   - **Default (`rightPanelMode === 'balances'`, `284px`):** `BalancesPanel.svelte` — unified Splitwise-style per-person list showing each involved member's converted net balance in `group.default_currency` (via historical FX from `balances.unified_summary`, without a Simplify Debts toggle card or horizontal member net bars), plus a calm FX status footnote when foreign currencies are converted, cached/stale, or unconverted offline. On desktop (`>= 768px`), hovering, focusing, or clicking a member row opens a portaled left-anchored breakdown popover (`.bp-breakdown-popover`, `{@attach portal}`, `z-index: var(--z-popover)`, 150ms hover-intent grace timer, layered capture-phase `Esc` isolation, `↑`/`↓`/`←`/`→` keyboard nav) featuring a quiet single-line inline currency-net summary (for multi-currency/foreign members) and hairline-separated **`Owed by` / `Owes` ledger rows grouped so each counterparty appears once** with their net converted total in `group.default_currency`. Hovering, focusing, or clicking any multi-currency or foreign amount (`≈…` with subtle dotted underline) opens a portaled floating currency breakdown card (`.bp-amt-breakdown-tip`, `{@attach portal}`, `z-index: 120`, 120ms hover-intent delay, viewport-clamped) listing each exact original currency (plus FX equivalents, opposite-direction badges, and net footer) where every currency row is directly clickable to settle. Clicking `Settle` on a single-currency counterparty opens `SettleModal` immediately in that exact original currency; clicking `Settle` on a multi-currency counterparty toggles an inline `Settle in:` exact-currency chip strip directly beneath that person's row (never passing converted totals to `SettleModal`). On mobile (`< 768px`), tapping a member row expands the hairline ledger inline inside the bottom sheet (`44px` row / `30px` settle touch targets), and tapping a multi-currency/foreign amount or multi-currency `Settle` expands the per-currency breakdown and exact-currency `Settle` buttons inline. Includes a collapsible Recent Settlements section with `Void` rollback.
   - **Inspecting (`rightPanelMode === 'inspector'`, `316px`):** `ExpenseInspector.svelte` — clicking any row background or pressing `Enter` swaps the right panel into a calm, read-only detail view on desktop (`>= 768px`) focused on contextual information: compact summary header (title, settle amount, date, payer, split/backfill note, inline-edit tip), FX breakdown (when `paid_currency !== settle_currency`), per-member split breakdown & direct `Settle` actions, linked settlement history with `Void` rollback, and active-settlement-guarded `Delete expense`. On mobile (`< 768px`), where the desktop inline-editable table is replaced by 2-line cards, the header exposes a mobile-only `Edit` toggle for editing title, date, amount/currency, payer, and split in the bottom sheet (while hiding desktop keyboard hints). Closing (`Esc`) returns to `BalancesPanel`.
   - **Hidden (`rightPanelMode === 'hidden'`, `0px`):** Toggled via `B` (also hides from `inspector`) or dismissed via `Esc` from `BalancesPanel`.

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
- **Currency pickers** (`QuickAddBar`, `ExpenseTable`, `ExpenseInspector` mobile edit, `BulkActionBar`) must restrict options to `group.available_currencies` (falling back to `[group.default_currency]`).

## Inline Expense Row Editing & Row-Scoped Hotkeys (`ExpenseTable.svelte` & `SplitPopover.svelte`)

- **Full 5-Field Inline Editing:** Expense title, date (`YYYY-MM-DD`), payer (`PopoverSelect` rendered as a compact chevron-free `24px` circular initial avatar inside a `28×28px` ring-on-hover trigger with deterministic Linear Light tint/ring for claimed members or dashed `#9ca3af` ring / `#6b7280` text for unclaimed seats, opening the full member list on click/`P`), split (`SplitPopover` in `mode="anchored"`, mounted once and positioned against the row's split pill), and amount (a single unified focused capsule pairing a quiet hover-to-change currency symbol `PopoverSelect` prefix restricted to `group.available_currencies` with a full-width right-aligned `.mono-num` input parsed via `BigInt` `parseToMinor`) are all edited directly inside `ExpenseTable` rows.
- **Exact-Split Inline Amount Handoff:** Changing the amount inline on an `exact` split expense holds the amount/currency patch in `pendingAmountPatch` and seamlessly opens the row's anchored `SplitPopover` with the new target total and banner hint (`Adjust exact shares to match ...`) so `Save split` merges both into a single atomic `PATCH /api/v1/expenses/{id}` (avoiding doomed `400 SPLIT_SUM_MISMATCH` requests); cancelling discards the pending amount patch cleanly.
- **Active-Settlement Guards:** Rows with settled splits (`settled_minor > 0`) disable inline payer and currency changes with explanatory tooltips (and toast feedback if `P` is pressed), show settled amounts per participant inside the anchored `SplitPopover`, and surface backend `409 EXPENSE_HAS_SETTLEMENTS` errors cleanly without silently clamping.
- **Strict `Esc` Isolation & Race Safety:** Pressing `Esc` during any inline text/date/amount edit, `PopoverSelect`, or anchored `SplitPopover` cancels/closes only that inline edit (captured before `App.svelte`) and never leaks up to dismiss the Balances panel or move focus to the Groups sidebar. In-flight anchored split saves ignore `Esc` / outside clicks; duplicate saves on `Enter` + `blur` and saves while `loadingGroup === true` are prevented.
- **Single Active Target Row & Right-Aligned Zero-Dead-Space Keycaps:** A single active target row is computed only when hotkeys can actually fire (`focusPane === 'expenses'`, no open modal/drawer/popover, not typing in `QuickAddBar` or any input, and no active inline edit). Hovered row takes priority while moving the pointer; `↑`/`↓` clears hover so keyboard focus immediately wins, and off-screen focused rows scroll into view before opening `P`/`T` popovers. All 6 row hotkeys (`E`, `D`, `P`, `T`, `A`, and the interactive keycap-only `[S]` settle button with an expanded `24×24px` hit target) sit consistently on the **right** of their element, collapse to `0px` (`max-width: 0; margin-left: 0; opacity: 0`) at rest so columns and amounts align cleanly with zero dead space, and glide smoothly open (`170ms cubic-bezier(0.16, 1, 0.3, 1)`, respecting `prefers-reduced-motion`) exclusively on the active target row.
- **Compact Split Pill, Internal Backfill Indicator & Instant Participant Hover Card:** Desktop split pills combine the internal `6px` emerald backfill dot on the left edge (when `split_type === 'equal' && split_scope === 'all_group'`), a 1-char monospace mode symbol (`=` equal, `#` exact, `%` percentage), legible `19px` participant mini-avatars (`-3.5px` overlap with `1.5px` cutout ring, up to 3 + `+N` overflow), and the gliding `[T]` hint, paired with a compact settlement progress badge (`✓` or `k/n`). Hovering `.et-split-pill` (non-touch, when `hotkeysActive` and no popover/editor is open) opens a portaled solid-white breakdown card (`.et-split-hover-card`, `{@attach portal}`, `position: fixed; z-index: var(--z-popover); pointer-events: none`, 120ms hover-intent delay, viewport-clamped) listing split mode/count, optional `All-group backfill` pill, and every participant's avatar, name (`(you)` / `Unclaimed`), exact `.mono-num` share, percentage (for `%` splits), and settled `✓`; it dismisses immediately on click, `T`/inline edit, `!hotkeysActive`, keyboard row navigation, pointer leave, scroll, or resize. Mobile (`< 768px`) cards mirror the 1-char format (`=` / `#` / `%` `· N`) inside `.et-m-split-pill` with the left-edge backfill dot and full `.sr-only` split summary text.

## Placeholder Member Chip Input & Historical Backfill (`InviteModal`, `CreateGroupModal`, `JoinView`)

- **Create Group Modal — Linear Settings Rows (`CreateGroupModal.svelte`):** Keeps three fields upfront — **Group name** paired side-by-side with **Default currency** (`PopoverSelect`, stacking to 1 column on `< 768px`), and **Add friends now (optional)** — and collapses hairline-ruled **Linear Settings Rows** (zero nested gray cards) inside a closed-by-default **Advanced settings** disclosure (`inert` when closed, right-aligned non-default summary):
  - **Available currencies** (`"Currencies this group can settle in."`, mirrored in `GroupHeader`'s Group Defaults popover): fixed-order inline currency tags with the default currency pinned (`disabled`) + right-aligned `+ Add` `PopoverSelect` (toggling never reorders/jumps rows; flex-wraps with `44px` touch targets on `< 768px`).
  - **Default split mode**: horizontal row with compact right-aligned `Equal` / `Exact` / `Percentage` segmented `radiogroup` (roving `tabindex` + Arrow-key navigation; stacks full-width on `< 768px`).
  - **Simplify debts**: hairline-aligned row with crisp `role="switch"` toggle.
- **Invite Modal — Minimal Progressive (`InviteModal.svelte`):**
  - **Shareable Invite Link Bar:** Soft-surface `.link-bar` preferring backend `res.invite_url` (falling back to `${origin}/join/${token}`) with a subtle `⌘I` hint (hidden on mobile) and inline `Copy` button. `InviteModal` is the sole owner of `⌘I` / `Ctrl+I` while open (preventing duplicate copy/toasts from `App.svelte` and guarding against copying while loading or rotating).
  - **Two-Click Rotate Confirmation & Stale-Response Guard:** `Rotate link` uses a quiet inline two-click confirmation (`Rotate link` → `Confirm rotate?`, auto-resetting on blur, `Esc`, close, or after 4s) before calling `api.invites.rotate`. Both `loadInvite` and `executeRotate` track a monotonic `inviteReqSeq` counter and check `activeGroupId` (a primitive `$derived` dependency so `addMembers` refreshes never reset `includeInExisting`, collapse the roster, or re-fetch invites).
  - **Collapsible Avatar-Stack Roster:** Group members rest as a compact overlapping initial-avatar summary row (`N members · M pending`, up to 6 avatars + `+N` overflow, claimed solid vs. unclaimed dashed) that smoothly expands on click (`aria-expanded`, `inert` when closed) to show the calm member list without heavy bordered pills.
- **Inline Chip/Bubble Input:** Both `InviteModal.svelte` (`.chip-box`) and `CreateGroupModal.svelte` (`.friend-chip-box`) wrap removable name pills inline with the text input and an inline action button while keeping focus continuously inside the field:
  - Typing `,` or `Shift+Enter` converts the current entry into a removable chip; pasting comma- or newline-separated lists splits on `/[,\r\n]+/`, trims, deduplicates case-insensitively, and converts all entries into chips.
  - `Backspace` on an empty input removes the last chip.
  - In `CreateGroupModal`, plain `Enter` on non-empty input turns text into a chip, while plain `Enter` on empty input submits `#create-group-form`. In `InviteModal`, `Enter` submits all queued chips plus any typed text via `appState.addMembers(...)` (single refresh + single summary toast), keeping the input `readonly` rather than `disabled` during the request and refocusing after completion for rapid consecutive entry.
- **Modal Initial Autofocus (`Modal.svelte`):** Prioritizes `[data-autofocus]:not([disabled]):not([tabindex="-1"])`, then the first editable non-readonly input/textarea inside `.modal-body`, and only falls back to header/general focusables (e.g. Close button) if none exist—so pressing `G` focuses `CreateGroupModal`'s Group name input and pressing `I` focuses `InviteModal`'s placeholder chip input immediately without leaking the trigger key.
- **Historical Expense Backfill Toggle:** When a group has eligible unsettled `"all group"` equal expenses (`backfill_eligible_expense_count > 0`), `InviteModal` renders a quiet inline default-checked checkbox row (`Also split across N existing expenses`) passed as `backfill_historical` to `POST /api/v1/groups/{id}/members`. Hovering, focusing, or tapping the dotted-underlined `N existing expenses` trigger opens a solid-white portaled tooltip (`.im-backfill-tooltip`, `{@attach portal}`, `z-index: var(--z-popover)`, viewport-clamped, capture-phase `Esc` isolation) listing up to 8 eligible expenses (title, short date, `.mono-num` settle amount) plus a `+ M more` summary when truncated or paginated. Likewise, `JoinView` defaults its historical backfill checkbox to checked when `backfill_eligible_expense_count > 0` while allowing opt-out before joining.

## Payment Method Helper (`SettleModal.svelte`)

Supports 5 recorded methods: `etransfer` (Interac e-Transfer), `venmo`, `zelle`, `cashapp`, `cash`.
- Displays the recipient's saved `payment_method` + `payment_handle` with one-click copy buttons (plus memo copy for Interac e-Transfer).
- **Deep links:** Generates `venmo://paycharge?...` and `https://cash.app/$<tag>` links only after `sanitizePaymentHandle` validates the handle, and **only embeds the numeric amount when `currency === "USD"`** (for non-USD currencies, omits the amount and displays a conversion note).
- Automatically switches `mode` from `balance_total` to `partial` if the user edits the amount below the full suggested balance.

## Keyboard Shortcuts (`App.svelte`, `Sidebar.svelte` & `ShortcutsModal.svelte`)

Strictly natural **Arrow keys** (no `J`/`K`). Disabled automatically while typing in inputs or when any modal, popover (`.ps-menu`, `.sp-popover`, `.gh-popover`, `.qa-sheet-backdrop`, `.bp-breakdown-popover`, `.bp-amt-breakdown-tip`, `.im-backfill-tooltip`), or mobile drawer is open. Supports two-pane keyboard focus (`expenses` ↔ `sidebar` on desktop `>= 768px`) synced with DOM focus and mouse clicks.

| Key | Action |
| :--- | :--- |
| `↑` / `↓` | Move expense row focus (or switch active group when focused in Groups sidebar) |
| `Shift + ↑ / ↓` | Extend contiguous multi-select range in expense table |
| `Space` or `X` | Toggle checkbox selection on focused row |
| `⌘A` / `Ctrl+A` | Select all visible expenses (expenses pane) |
| `Enter` | Inspect focused expense (or return to expenses from Groups sidebar) |
| `→` | Return keyboard focus from Groups sidebar to first expense row |
| `Esc` | Top-down dismissal: active inline edit → topmost modal/popover/drawer → clear selection → inspector to Balances → hide Balances → focus left Groups sidebar (desktop) |
| `E` / `D` / `P` / `T` / `A` | **Hovered / focused row only (`expenses` pane):** edit Title, Date, Paid by, Split, or Amount inline |
| `S` | **Hovered / focused row only (`expenses` pane):** open Settle Modal for the active row (prefers current user's unsettled share) |
| `C` | Focus Quick Add expense title (opens Quick Add bottom sheet on mobile) |
| `Backspace` / `Delete` | Delete selected expenses or focused/inspected expense (disabled in Groups sidebar) |
| `B` | Toggle right Balances panel (`hidden` ↔ `balances`; also hides from `inspector`) |
| `G` | Open Create Group modal (autofocuses Group name) |
| `I` | Open Invite modal (autofocuses Add placeholder members) |
| `⌘I` / `Ctrl+I` | Copy active group's canonical shareable invite link directly to clipboard (workspace when no modal is open, or owned directly by `InviteModal` while open) |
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
