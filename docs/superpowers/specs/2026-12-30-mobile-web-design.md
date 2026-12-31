# Mobile web rework: design

Status: approved by Kyle 2026-12-30. Mockup: `.context/artifacts/mobile-add-expense/index.html` (option A).

## Why

Kyle's pain with other bill splitters: you have to download an app, and their mobile sites are bad. Receipt Club should feel good enough in a phone browser that nobody misses an app. The reference device is an iPhone 14 Pro running Vivaldi, which uses the same WebKit engine as Safari.

## Goals

1. Adding "I paid, split equally" takes a title, an amount and one tap, with nothing hidden behind the keyboard.
2. The page never zooms, jumps or goes blank when a field gets focus.
3. The three main actions (scan, add, balances) sit in thumb reach.
4. Overlays behave the way a phone user expects: they come from the bottom, drag down to close, and Back closes them.

**Non-goals:** a native app, offline use, push notifications, dark mode, landscape layout, swipe actions on rows, new expense fields, and any API or schema change. Desktop layout stays as it is, apart from the balances icon.

**This has failed if** the keyboard ever covers the field being typed in, or fixing phones breaks pinch-zoom, desktop shortcuts or the landing page demo.

## What we found

18 screens in Playwright WebKit at iPhone 14 Pro size, plus reading the code.

| # | Finding | Evidence |
|---|---|---|
| 1 | Focusing a field zooms the page | Most inputs are 12–14px. iOS zooms below 16px. Create group, Invite names and Settle amount are already 16px or more |
| 2 | Enter on Description blanks the screen | Not reproduced: needs a real iOS keyboard. Likely cause: `handleTitleKeydown` in `QuickAddBar.svelte` calls `focus()` without `preventScroll`, inside a `position: fixed` sheet that ignores the keyboard |
| 3 | Back with the add sheet open leaves the site | Reproduced. Overlays never touch browser history |
| 4 | Back from an expense opens Balances, not the list | `handleCloseInspector` in `App.svelte` leaves the mobile panel open |
| 5 | The sheet drag handle does nothing | `.rp-sheet-handle` has no handlers |
| 6 | Settle, invite, create group, scan and settings are centred dialogs | `Modal.svelte` has a `sheet` variant that the app doesn't use |
| 7 | Many controls are 25–30px tall | Measured. Apple recommends 44px |
| 8 | Scan says "Drop a receipt" on a phone | `ScanReceiptModal.svelte` |
| 9 | Invite can only copy its link | No `navigator.share` anywhere |
| 10 | No home screen icon or full-screen mode | No manifest or `apple-touch-icon` |
| 11 | Sheet footers ignore the home indicator | No safe-area padding in `QuickAddBar` or the right panel |

## Approaches

**Composer (Kyle picked A from the mockup, 2026-12-30)**
- **A. Compact, chosen.** Payer and split become a sentence of two buttons. Everything fits above the keyboard. Changing payer or split costs one extra tap.
- **B. Full form.** Every option is visible, but split and Add sit below the keyboard.

**How sheets get built (Claude's call)**
- **One shared mobile sheet, chosen.** Keyboard, Back, drag and safe-area behaviour live in one place, and every overlay uses it. More work up front, and each overlay has to move over.
- **Patch each overlay.** Faster to start, but the same four behaviours would be written about eight times and drift apart.
- **A sheet library.** The behaviour comes ready-made, but we'd be fitting it around our own portals, focus handling and the contained phone demo.

## Design

Applies below 768px unless stated. Items marked † are Claude's calls and weren't in the mockup.

### 1. Shared sheet
- Slides up from the bottom, with rounded top corners, a dimmed backdrop and a drag handle. Page behind doesn't scroll.
- Its height and position follow the visible area above the keyboard (`visualViewport`). If content doesn't fit, the body scrolls and the main button stays pinned.
- Closes by X, backdrop tap, drag down on the handle or header, Escape, or browser Back.
- **Back closes only the topmost sheet.** Closing a sheet any other way leaves no extra history entry, so Back never needs pressing twice. Reloading with a sheet open shows the page without it.
- † **Closing never silently loses work.**
  - The composer keeps its draft, including the split, until the expense is added or the group changes. Today it keeps everything except the split, which resets to the group default.
  - Scan results, receipt items, expense edits and a part-filled new group ask "Discard changes?" when closed by any route. With nothing entered, they just close.
  - A sheet can't be closed while it is saving.
- † **Back also closes overlays that aren't sheets:** the groups drawer, command palette, shortcuts list, emoji picker, receipt photo viewers, and the itemized menus and person picker. Their look doesn't change.
- Respects reduced motion and the bottom safe area. Works contained inside the landing page phone, where it must not touch history, body scroll or the viewport.

### 2. Inputs and touch targets
- † Text inputs are at least 16px on any touch device, at any width, because a phone in landscape gets the desktop layout. Do not set `maximum-scale` or `user-scalable=no`, which would block pinch-zoom on some browsers.
- Every programmatic focus inside a sheet uses `preventScroll`. The sheet scrolls the field into view itself.
- Buttons and rows are at least 44px in both directions. Where a control should look smaller, its hit area is still 44px. Text links inside paragraphs are exempt.

### 3. Composer
- Order: description, large amount with currency button, "Paid by [You] split [Equally]", Add expense.
- Opens with Description focused. Enter goes to Amount. Enter on Amount adds the expense when valid, as today.
- Tapping the payer or split button hides the keyboard and opens its choices below the form. Tapping a text field closes the choices.
- Choosing a payer closes the payer list. The split panel keeps Equal, Exact, %, Items, the per-person list and the "include future members" option. Items hands the draft to the receipt screen, as today.
- The split button always says what will happen: `Equally`, `Equally, 4 of 5`, `Exact`, `By %`.
- † **Exact and % need the keyboard**, so choosing one switches the sheet to its own view: "Split CA$84.50", the amount left to assign, a scrolling list of people, and Done. Back and Done both return to the composer and keep the values. If shares don't add up, the split button turns red with the amount left and Add is disabled.
- † **Untouched Exact shares follow the amount.** They're filled evenly as it's typed, so groups that default to Exact can still add in one tap. Once someone edits a share, changing the amount leaves their numbers alone and shows what's left.
- † When the currency isn't the group default, one extra row shows the estimated converted amount. Tapping it turns the same row into an input. It's the existing manual FX feature in less space.
- The date stays today, as now, and is editable from the expense.
- Validation rules, payload and rounding don't change. The even fill uses the existing equal-split maths.

### 4. Bottom bar
- Floats over the expense list: camera (56px glass circle), Add an expense (wide dark glass), balances (56px glass circle). Reuse `components/glass/`.
- Replaces the top "Add an expense / Scan" bar and the header's balances button on mobile. The list gets enough bottom padding that the last row clears the bar.
- Shown only on a group's expense list, including an empty one. Hidden while any sheet is open.
- **Balances icon:** the existing `scale` icon replaces `panel-right` in the desktop header and command palette, and the arrows icon in the landing demo's bar, so it's the same everywhere. † The command palette already uses `scale` for Simplify Debts, so that entry takes the arrows icon that Balances already shows beside "Simplified debts".

### 5. Expense and Balances sheets
- Both use the shared sheet. Opened from the list, an expense's back button reads "Expenses" and returns to the list. Desktop keeps "Balances".
- Editing an expense follows the input, target and keyboard rules above. Its layout otherwise stays the same.

### 6. Other overlays
- Settle, invite, create group, settings, scan and payout setup open as sheets on mobile. Content and order stay the same.
- Pickers (`PopoverSelect`) stay as popovers but must stay inside the visible area above the keyboard.
- The group settings popover becomes a sheet.

### 7. Scan
- The mobile screen offers large Take photo and Choose from library buttons, then Enter by hand. No drop wording.
- † The camera button in the bar opens this screen the first time, because the note that photos go to an AI provider must be seen before a photo is sent. After that, on the same device, it opens the camera straight away with this screen behind it, so cancelling still leaves the other options.

### 8. Sharing and home screen
- Invite and shared-expense links offer Share, which opens the phone's share sheet, next to Copy. Where sharing isn't supported, only Copy shows. Cancelling the share sheet is not an error.
- Add a web manifest, a 180px touch icon and a full-screen display mode. † No service worker and no "install me" prompts.

## Order of work

Each item becomes one issue in the `kata` epic and can ship alone.

1. `dd8v` 16px inputs and `preventScroll`. This is the quickest relief for the zoom and probably the grey screen.
2. `gkqe` Shared sheet
3. `5k9g` Compact composer (needs 2)
4. `7vxb` Bottom bar and balances icon (needs 3)
5. `855d` Expense and Balances sheets (needs 2)
6. `578r` Remaining overlays as sheets (needs 2)
7. `t076` Scan on mobile (needs 4 and 6)
8. `ad2k` Share button and home screen support
9. `xcgw` Touch target sweep, then a final pass on Kyle's phone

## Constraints

- `AGENTS.md` rules hold: no native `<select>`, integer money, no expense categories, invite tokens never logged.
- The landing demo runs the real `QuickAddBar`, `BalancesPanel` and `ExpenseInspector`. Its autoplay finds elements by `data-demo` (`qa-trigger`, `qa-title`, `qa-amount`, `qa-payer`, `qa-submit`, `open-balances`, `bp-member-<id>`) and stops silently if one is missing, so those hooks must survive and the demo must be watched end to end after items 2–5.
- `App.svelte` decides when to pause shortcuts and background sync by checking which overlays are open. New sheets must be included in those checks.
- `docs/frontend-and-ux.md` is updated in the same change as each item.

## Verification

- The web app has no automated UI tests. † Add a small Playwright WebKit suite as a dev dependency, run at iPhone 14 Pro size: add an expense, change payer, exact split, Back on each sheet, back from an expense, input sizes and target sizes.
- Playwright can't show the iOS keyboard, focus zoom or the grey screen. Items 1, 2, 3 and 9 are only done after Kyle checks them on the phone.

## Left to the builder

Component boundaries, how history entries are tracked, drag thresholds, animation timing, and how the glass styles are shared.
