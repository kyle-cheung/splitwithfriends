<script lang="ts" module>
  // Persist last-used currency per group.id during the session for multi-receipt trip logging
  const lastCurrencyByGroup = new Map<string, string>();
</script>

<script lang="ts">
  import { flushSync, tick, untrack } from 'svelte';
  import Icon from './Icon.svelte';
  import PopoverSelect, { type PopoverSelectOption } from './PopoverSelect.svelte';
  import ReceiptCaptureModal from './ReceiptCaptureModal.svelte';
  import ReceiptLightbox from './ReceiptLightbox.svelte';
  import ReceiptSlot from './ReceiptSlot.svelte';
  import Sheet from './Sheet.svelte';
  import type { ScanReceiptOpenOptions } from './ScanReceiptModal.svelte';
  import SplitPopover from './SplitPopover.svelte';
  import CompactComposer, { type ComposerView } from './composer/CompactComposer.svelte';
  import type { ComposerFx } from './composer/ComposerFxRow.svelte';
  import SharesFooter from './composer/SharesFooter.svelte';
  import { api } from '../api/client';
  import {
    formatMinor,
    getCurrencyInfo,
    minorToInputString,
    parseToMinor,
    amountPlaceholder,
  } from '../currency';
  import { compressReceiptImage } from '../imageCompress';
  import type {
    CreateExpensePayload,
    FXRateApplied,
    Group,
    GroupBalancesResponse,
    GroupMember,
  } from '../types';
  import { focusInView } from '../focusInView';
  import { useOverlay } from '../overlays/stack.svelte';
  import { SplitEditor, type SplitEditorConfig } from '../splitEditor.svelte';
  import { extractErrorMessage } from '../stores/app.svelte';
  import { toast } from '../stores/toast.svelte';

  const MAX_AMOUNT_MINOR = 1_000_000_000_000_000;
  const DATE_RE = /^\d{4}-\d{2}-\d{2}$/;
  const instanceId = Math.random().toString(36).slice(2, 8);
  const desktopAmountErrorId = `qa-amt-err-${instanceId}`;
  const desktopFxErrorId = `qa-fx-err-${instanceId}`;

  interface Props {
    group: Group;
    members: GroupMember[];
    currentMemberId: string | null;
    balances?: GroupBalancesResponse | null;
    submitting?: boolean;
    forceMobile?: boolean;
    containedSheet?: boolean;
    hideBackfill?: boolean;
    initialCurrency?: string;
    defaultDate?: string;
    onCreateExpense: (payload: CreateExpensePayload) => boolean | void | Promise<boolean | void>;
    onOpenScanReceipt?: (opts?: 'scan' | 'manual' | ScanReceiptOpenOptions) => void;
    /** Focus moved into the mobile sheet, which renders outside this component's parent. */
    onSheetFocus?: () => void;
    /** The mobile composer sheet opened or closed. */
    onSheetOpenChange?: (open: boolean) => void;
  }

  let {
    group,
    members,
    currentMemberId,
    balances = null,
    submitting = false,
    forceMobile = false,
    containedSheet = false,
    hideBackfill = false,
    initialCurrency,
    defaultDate,
    onCreateExpense,
    onOpenScanReceipt,
    onSheetFocus,
    onSheetOpenChange,
  }: Props = $props();

  let title = $state('');
  let amountInput = $state('');
  let paidCurrency = $state('USD');
  let paidByMemberId = $state('');
  let expenseDate = $state('');
  let manualFxOpen = $state(false);
  let settleAmountInput = $state('');
  let fxAutoPrefilled = $state(false);
  let splitResetNonce = $state(0);
  let mobileSheetOpen = $state(false);

  // Staged receipt photo ($0 raw upload — zero AI until user enters Itemize)
  let stagedReceiptId = $state<string | null>(null);
  let stagedPreviewUrl = $state<string | null>(null);
  let committedPreviewUrl: string | null = null;
  let uploadingReceipt = $state(false);
  let barDragActive = $state(false);
  let captureModalOpen = $state(false);
  let lightboxOpen = $state(false);
  let receiptUploadSeq = 0;
  let receiptUploadAbort: AbortController | null = null;
  let barDragDepth = 0;
  // The capture sheet is showing `Receipt added` for a photo already staged here
  let receiptChoiceOpen = false;
  // Items was opened from the split, so Back from it reopens the split
  let splitOnReturn = false;

  let composerView = $state<ComposerView>('form');
  let composerRef = $state<{ returnToForm: () => Promise<void>; showSplitChoices: () => void } | null>(null);
  // Started in the sheet, so composer split rules apply until it is added or cleared
  let isSheetDraft = $state(false);

  let desktopTitleEl = $state<HTMLInputElement | null>(null);
  let desktopAmountEl = $state<HTMLInputElement | null>(null);
  let mobileTitleEl = $state<HTMLInputElement | null>(null);
  let mobileAmountEl = $state<HTMLInputElement | null>(null);
  let fxInputEl = $state<HTMLInputElement | null>(null);
  let mobileFxInputEl = $state<HTMLInputElement | null>(null);

  let lastGroupId = '';
  let lastInitialCurrency = '';
  let lastDefaultDate = '';

  function getAmountValidationError(raw: string, currency: string): string | null {
    let s = raw.trim();
    if (!s) return null;

    const info = getCurrencyInfo(currency);
    const sym = info.symbol.trim();
    if (sym && s.startsWith(sym)) {
      s = s.slice(sym.length).trimStart();
    } else if (info.symbol.includes('$') && s.startsWith('$')) {
      s = s.slice(1).trimStart();
    }

    if (!s) return 'Enter a valid amount';
    if (s.startsWith('-')) return 'Enter a positive amount';

    const parsed = parseToMinor(raw, currency);
    if (parsed !== null) {
      if (parsed > MAX_AMOUNT_MINOR) return 'Amount is too large';
      return null;
    }

    if (info.decimals === 0 && s.includes('.')) {
      return `${info.code} has no decimals`;
    }

    if (info.decimals > 0) {
      if (s === '.') return null;
      const dotIdx = s.indexOf('.');
      if (dotIdx !== -1 && s.indexOf('.', dotIdx + 1) === -1) {
        const frac = s.slice(dotIdx + 1);
        if (frac.length > info.decimals && /^\d+$/.test(frac)) {
          return `Max ${info.decimals} decimal places`;
        }
      }
    }

    return 'Enter a valid amount';
  }

  function convertMinorWithRate(
    amountMinor: number,
    fromCode: string,
    toCode: string,
    rateStr: string,
    inverse: boolean,
  ): number | null {
    if (amountMinor <= 0) return null;
    const cleaned = rateStr.trim();
    if (!/^\d+(\.\d+)?$/.test(cleaned)) return null;
    const [intPart, fracPart = ''] = cleaned.split('.');
    const rawNum = BigInt((intPart + fracPart).replace(/^0+(?=\d)/, '') || '0');
    const rawDen = 10n ** BigInt(fracPart.length);
    if (rawNum <= 0n || rawDen <= 0n) return null;

    const rateNum = inverse ? rawDen : rawNum;
    const rateDen = inverse ? rawNum : rawDen;

    const fromDecimals = getCurrencyInfo(fromCode).decimals;
    const toDecimals = getCurrencyInfo(toCode).decimals;

    let num: bigint;
    let den: bigint;
    if (toDecimals >= fromDecimals) {
      num = BigInt(amountMinor) * rateNum * (10n ** BigInt(toDecimals - fromDecimals));
      den = rateDen;
    } else {
      num = BigInt(amountMinor) * rateNum;
      den = rateDen * (10n ** BigInt(fromDecimals - toDecimals));
    }

    const rounded = (num + den / 2n) / den;
    if (rounded <= 0n || rounded > BigInt(MAX_AMOUNT_MINOR)) return null;
    return Number(rounded);
  }

  let fullGroupMembers = $derived(
    members.filter((m) => m.access_scope !== 'expense_only'),
  );

  function defaultPayerId(): string {
    if (currentMemberId && fullGroupMembers.some((m) => m.id === currentMemberId)) {
      return currentMemberId;
    }
    return fullGroupMembers[0]?.id ?? '';
  }

  function groupCurrencyList(): string[] {
    const raw =
      group.available_currencies && group.available_currencies.length > 0
        ? group.available_currencies
        : [group.default_currency];
    const unique = Array.from(new Set(raw.map((c) => c.trim().toUpperCase()).filter(Boolean)));
    return unique.length > 0 ? unique : ['USD'];
  }

  function resolvePreferredCurrency(): string {
    const allowed = groupCurrencyList();
    if (initialCurrency) {
      const initCode = initialCurrency.trim().toUpperCase();
      if (allowed.includes(initCode)) {
        return initCode;
      }
    }
    const remembered = lastCurrencyByGroup.get(group.id);
    if (remembered && allowed.includes(remembered)) {
      return remembered;
    }
    if (remembered && !allowed.includes(remembered)) {
      lastCurrencyByGroup.delete(group.id);
    }
    const def = group.default_currency?.trim().toUpperCase();
    if (def && allowed.includes(def)) {
      return def;
    }
    return allowed[0];
  }

  function handleCurrencySelect(val: string): void {
    paidCurrency = val;
    lastCurrencyByGroup.set(group.id, val);
    if (manualFxOpen && fxAutoPrefilled) {
      settleAmountInput = '';
    }
  }

  function resolvePreferredDate(): string {
    const trimmed = defaultDate?.trim();
    if (trimmed && DATE_RE.test(trimmed)) {
      return trimmed;
    }
    return formatLocalDate();
  }

  function abortReceiptUpload(): void {
    receiptUploadSeq += 1;
    if (receiptUploadAbort) {
      receiptUploadAbort.abort();
      receiptUploadAbort = null;
    }
    uploadingReceipt = false;
  }

  function revokeStagedPreview(url: string | null = stagedPreviewUrl): void {
    if (url && url.startsWith('blob:')) {
      URL.revokeObjectURL(url);
    }
  }

  function clearStagedReceipt(): void {
    abortReceiptUpload();
    revokeStagedPreview(stagedPreviewUrl);
    if (committedPreviewUrl && committedPreviewUrl !== stagedPreviewUrl) {
      revokeStagedPreview(committedPreviewUrl);
    }
    committedPreviewUrl = null;
    stagedReceiptId = null;
    stagedPreviewUrl = null;
    lightboxOpen = false;
  }

  $effect(() => {
    return () => {
      abortReceiptUpload();
      revokeStagedPreview(stagedPreviewUrl);
      if (committedPreviewUrl && committedPreviewUrl !== stagedPreviewUrl) {
        revokeStagedPreview(committedPreviewUrl);
      }
      committedPreviewUrl = null;
    };
  });

  function isSupportedImageFile(file: File): boolean {
    if (file.type.startsWith('image/')) return true;
    return /\.(jpe?g|png|webp|heic|heif|gif)$/i.test(file.name);
  }

  function resetToDefaults(): void {
    title = '';
    amountInput = '';
    paidCurrency = resolvePreferredCurrency();
    paidByMemberId = defaultPayerId();
    expenseDate = resolvePreferredDate();
    manualFxOpen = false;
    settleAmountInput = '';
    fxAutoPrefilled = false;
    splitResetNonce += 1;
    isSheetDraft = false;
    clearStagedReceipt();
  }

  function showSheet(): void {
    composerView = 'form';
    isSheetDraft = true;
    mobileSheetOpen = true;
  }

  // Sync defaults whenever active group changes or payer/currency/date constraints change
  $effect(() => {
    const gid = group.id;
    const initCur = (initialCurrency ?? '').trim().toUpperCase();
    const defDate = (defaultDate ?? '').trim();
    if (gid !== lastGroupId) {
      lastGroupId = gid;
      lastInitialCurrency = initCur;
      lastDefaultDate = defDate;
      resetToDefaults();
      return;
    }
    if (initCur !== lastInitialCurrency) {
      lastInitialCurrency = initCur;
      paidCurrency = resolvePreferredCurrency();
    }
    if (defDate !== lastDefaultDate) {
      lastDefaultDate = defDate;
      expenseDate = resolvePreferredDate();
    }
    if (!paidByMemberId || !fullGroupMembers.some((m) => m.id === paidByMemberId)) {
      paidByMemberId = defaultPayerId();
    }
    const allowed = groupCurrencyList();
    if (!allowed.includes(paidCurrency)) {
      lastCurrencyByGroup.delete(gid);
      paidCurrency = resolvePreferredCurrency();
    }
  });

  // Reset manual FX override if paidCurrency becomes group.default_currency
  $effect(() => {
    if (paidCurrency === group.default_currency) {
      manualFxOpen = false;
      settleAmountInput = '';
      fxAutoPrefilled = false;
    }
  });

  export async function focusTitle(): Promise<void> {
    if (forceMobile || (typeof window !== 'undefined' && window.innerWidth < 768)) {
      // iOS opens the keyboard only if focus happens inside the tap's own call stack, so don't await first
      flushSync(showSheet);
      mobileTitleEl?.focus({ preventScroll: true });
      return;
    }
    await tick();
    focusInView(desktopTitleEl);
  }

  export function clearDraft(): void {
    resetToDefaults();
    mobileSheetOpen = false;
  }

  /** Opens the composer with a title and amount already filled in, ready to review and submit. */
  export async function startDraft(draft: { title: string; amount: string }): Promise<void> {
    title = draft.title;
    amountInput = draft.amount;
    // Called from an effect, where focusTitle's flushSync would run inside Svelte's own flush and break it
    await tick();
    await focusTitle();
  }

  /** Stage an image file directly into the composer ($0 upload, zero AI). */
  export async function stageImageFile(file: File): Promise<void> {
    if (containedSheet || submitting) return;
    if (!isSupportedImageFile(file)) {
      toast.error('Drop a JPEG, PNG, or WebP receipt photo');
      return;
    }

    abortReceiptUpload();
    const seq = ++receiptUploadSeq;
    const controller = new AbortController();
    receiptUploadAbort = controller;

    const prevReceiptId = stagedReceiptId;
    let nextPreviewUrl: string | null = null;
    uploadingReceipt = true;

    try {
      const prepared = await compressReceiptImage(file);
      if (seq !== receiptUploadSeq || controller.signal.aborted) return;

      nextPreviewUrl = URL.createObjectURL(prepared);
      stagedPreviewUrl = nextPreviewUrl;

      const res = await api.receipts.upload(prepared, controller.signal);
      if (seq !== receiptUploadSeq || controller.signal.aborted) {
        if (nextPreviewUrl) URL.revokeObjectURL(nextPreviewUrl);
        return;
      }

      if (committedPreviewUrl && committedPreviewUrl !== nextPreviewUrl) {
        revokeStagedPreview(committedPreviewUrl);
      }
      committedPreviewUrl = nextPreviewUrl;
      stagedReceiptId = res.receipt_id;
      uploadingReceipt = false;
      receiptUploadAbort = null;

      await focusAfterReceiptStaged();
    } catch (err) {
      if (nextPreviewUrl) {
        URL.revokeObjectURL(nextPreviewUrl);
      }
      if (
        seq !== receiptUploadSeq ||
        controller.signal.aborted ||
        (err instanceof DOMException && err.name === 'AbortError')
      ) {
        return;
      }
      stagedReceiptId = prevReceiptId;
      stagedPreviewUrl = committedPreviewUrl;
      uploadingReceipt = false;
      receiptUploadAbort = null;
      toast.error(extractErrorMessage(err, 'Could not upload receipt photo'));
    }
  }

  async function focusAfterReceiptStaged(): Promise<void> {
    if (forceMobile || (typeof window !== 'undefined' && window.innerWidth < 768)) {
      if (!mobileSheetOpen) {
        showSheet();
      }
      await tick();
      if (!title.trim()) {
        mobileTitleEl?.focus({ preventScroll: true });
      }
      return;
    }
    await tick();
    if (!title.trim()) {
      focusInView(desktopTitleEl);
    } else if (paidMinor <= 0) {
      focusInView(desktopAmountEl);
    }
  }

  /** Open photo-only capture to stage a receipt in the composer ($0, no AI). */
  export function openPhotoCapture(): void {
    if (submitting) return;
    if (containedSheet) {
      openItemizedModal('scan');
      return;
    }
    captureModalOpen = true;
  }

  function handleReceiptSlotClick(): void {
    if (submitting || uploadingReceipt) return;
    if (stagedReceiptId || stagedPreviewUrl) {
      lightboxOpen = true;
    } else {
      captureModalOpen = true;
    }
  }

  async function handleCaptureUploaded(result: {
    receiptId: string;
    previewUrl: string;
    file: File;
    choosing: boolean;
  }): Promise<void> {
    // Finished after the capture sheet closed: don't stage it or reopen anything
    if (!captureModalOpen) {
      revokeStagedPreview(result.previewUrl);
      return;
    }
    abortReceiptUpload();
    revokeStagedPreview(stagedPreviewUrl);
    if (committedPreviewUrl && committedPreviewUrl !== stagedPreviewUrl) {
      revokeStagedPreview(committedPreviewUrl);
    }
    committedPreviewUrl = result.previewUrl;
    stagedReceiptId = result.receiptId;
    stagedPreviewUrl = result.previewUrl;
    if (result.choosing) {
      receiptChoiceOpen = true;
      return;
    }
    captureModalOpen = false;
    await focusAfterReceiptStaged();
  }

  /** Every way out of the capture sheet. From `Receipt added` it lands in the add-expense sheet. */
  function closeCapture(): void {
    captureModalOpen = false;
    if (!receiptChoiceOpen) return;
    receiptChoiceOpen = false;
    if (!mobileSheetOpen) showSheet();
  }

  function justAttachReceipt(): void {
    // iOS opens the keyboard only for a focus inside the tap, so mount the sheet now and focus at once
    flushSync(closeCapture);
    if (!title.trim()) mobileTitleEl?.focus({ preventScroll: true });
  }

  function splitReceiptByItem(): void {
    receiptChoiceOpen = false;
    captureModalOpen = false;
    openItemizedModal('scan', false, true);
  }

  function hasDraggedFiles(e: DragEvent): boolean {
    const types = e.dataTransfer?.types;
    if (!types) return false;
    return Array.from(types).includes('Files');
  }

  function handleBarDragEnter(e: DragEvent): void {
    if (containedSheet || submitting || !hasDraggedFiles(e)) return;
    e.preventDefault();
    barDragDepth += 1;
    barDragActive = true;
  }

  function handleBarDragOver(e: DragEvent): void {
    if (containedSheet || submitting || !hasDraggedFiles(e)) return;
    e.preventDefault();
    if (e.dataTransfer) {
      e.dataTransfer.dropEffect = 'copy';
    }
    barDragActive = true;
  }

  function handleBarDragLeave(e: DragEvent): void {
    if (!barDragActive) return;
    e.preventDefault();
    barDragDepth = Math.max(0, barDragDepth - 1);
    if (barDragDepth === 0) {
      barDragActive = false;
    }
  }

  function handleBarDrop(e: DragEvent): void {
    if (containedSheet || !hasDraggedFiles(e)) return;
    e.preventDefault();
    e.stopPropagation();
    barDragDepth = 0;
    barDragActive = false;
    if (submitting) return;
    const files = e.dataTransfer?.files;
    const file = files?.[0];
    if (files && files.length > 1) {
      toast.info('Only one receipt photo per expense — using the first photo');
    }
    if (file) {
      void stageImageFile(file);
    }
  }

  function handleBarPaste(e: ClipboardEvent): void {
    if (containedSheet || submitting) return;
    const data = e.clipboardData;
    if (!data) return;

    let imageFile: File | null = null;
    if (data.items && data.items.length > 0) {
      for (const item of Array.from(data.items)) {
        if (item.kind === 'file' && item.type.startsWith('image/')) {
          imageFile = item.getAsFile();
          if (imageFile) break;
        }
      }
    }
    if (!imageFile && data.files && data.files.length > 0) {
      for (const file of Array.from(data.files)) {
        if (file.type.startsWith('image/')) {
          imageFile = file;
          break;
        }
      }
    }
    if (imageFile) {
      e.preventDefault();
      void stageImageFile(imageFile);
    }
  }

  /**
   * `fromSplit`: Items in the split itemizes this expense, and Back on a phone comes back to the split.
   * `fromPhoto`: `Split by item` on `Receipt added` itemizes this expense too, and Back comes to the sheet.
   */
  function openItemizedModal(initialTab: 'scan' | 'manual', fromSplit = false, fromPhoto = false): void {
    if (submitting || uploadingReceipt) return;
    const fromSheet = mobileSheetOpen;
    mobileSheetOpen = false;
    splitOnReturn = fromSplit;
    onOpenScanReceipt?.({
      initialTab,
      title: title.trim() || undefined,
      currency: paidCurrency,
      paidByMemberId: paidByMemberId || undefined,
      receiptId: stagedReceiptId ?? undefined,
      previewUrl: stagedPreviewUrl ?? undefined,
      fromQuickAdd: true,
      fromComposer: fromSplit || fromPhoto,
      backToComposer: (fromSplit && fromSheet) || fromPhoto,
      camera: initialTab === 'scan' && !stagedReceiptId,
    });
  }

  const openItemsFromSplit = (): void =>
    openItemizedModal(stagedReceiptId ? 'scan' : 'manual', true);

  /** Back from Items: the sheet again, draft as it was, at the split if Items was opened from there. */
  export async function returnFromItems(): Promise<void> {
    if (splitOnReturn) mobileSheetOpen = true;
    else showSheet();
    await tick();
    if (splitOnReturn && composerView === 'form') composerRef?.showSplitChoices();
  }

  export async function openSheet(): Promise<void> {
    showSheet();
    await tick();
  }

  export function openScan(): void {
    openItemizedModal('scan');
  }

  export function closeSheet(): void {
    mobileSheetOpen = false;
  }

  /** Escape for a contained sheet, which has no overlay stack: leave Exact / % first, then close. */
  export function handleEscape(): boolean {
    if (!mobileSheetOpen) return false;
    if (submitting) return true;
    if (composerView === 'shares') leaveShares();
    else mobileSheetOpen = false;
    return true;
  }

  $effect(() => {
    const open = mobileSheetOpen;
    untrack(() => onSheetOpenChange?.(open));
  });

  export function setDemoValues(values: {
    title?: string;
    amount?: string;
    currency?: string;
    paidByMemberId?: string;
  }): void {
    if (values.title !== undefined) title = values.title;
    if (values.amount !== undefined) amountInput = values.amount;
    if (values.currency !== undefined) {
      const code = values.currency.trim().toUpperCase();
      if (groupCurrencyList().includes(code)) {
        paidCurrency = code;
      }
    }
    if (
      values.paidByMemberId !== undefined &&
      fullGroupMembers.some((m) => m.id === values.paidByMemberId)
    ) {
      paidByMemberId = values.paidByMemberId;
    }
  }

  export async function submitDemo(): Promise<void> {
    await handleSubmit();
  }

  let currencyOptions = $derived<PopoverSelectOption[]>(
    groupCurrencyList().map((code) => {
      const info = getCurrencyInfo(code);
      return {
        value: info.code,
        label: info.code,
        sublabel: info.name,
        badge: info.symbol.trim(),
      };
    }),
  );

  function formatMemberLabel(m: GroupMember): string {
    if (m.id === currentMemberId && m.display_name.trim().toLowerCase() !== 'you') {
      return `${m.display_name} (you)`;
    }
    return m.display_name;
  }

  let memberOptions = $derived<PopoverSelectOption[]>(
    fullGroupMembers.map((m) => ({
      value: m.id,
      label: formatMemberLabel(m),
      sublabel: m.user_id ? undefined : 'Unclaimed',
    })),
  );

  let paidMinor = $derived(parseToMinor(amountInput, paidCurrency) ?? 0);
  let amountError = $derived(getAmountValidationError(amountInput, paidCurrency));
  let showFxPrompt = $derived(
    Boolean(group.default_currency) && paidCurrency !== group.default_currency,
  );
  let manualSettleMinor = $derived(
    manualFxOpen && showFxPrompt
      ? (parseToMinor(settleAmountInput, group.default_currency) ?? 0)
      : 0,
  );
  let settleAmountError = $derived(
    manualFxOpen && showFxPrompt
      ? getAmountValidationError(settleAmountInput, group.default_currency)
      : null,
  );
  let hasActiveManualFx = $derived(
    manualFxOpen &&
      showFxPrompt &&
      !settleAmountError &&
      manualSettleMinor > 0 &&
      manualSettleMinor <= MAX_AMOUNT_MINOR,
  );

  // Cached FX rate lookup from balances.unified_summary.fx_status.rates_applied.
  // Pick the newest matching entry by effective_date || rate_date (array is ascending/oldest-first).
  let cachedFxEntry = $derived.by(() => {
    if (!showFxPrompt) return null;
    const rates = balances?.unified_summary?.fx_status?.rates_applied;
    if (!rates || rates.length === 0) return null;
    const from = paidCurrency.toUpperCase();
    const to = group.default_currency.toUpperCase();

    const pickNewest = (
      predicate: (r: FXRateApplied) => boolean,
    ): FXRateApplied | null => {
      let best: FXRateApplied | null = null;
      let bestDate = '';
      for (const r of rates) {
        if (!predicate(r)) continue;
        const d = r.effective_date || r.rate_date || '';
        if (!best || d >= bestDate) {
          best = r;
          bestDate = d;
        }
      }
      return best;
    };

    const direct = pickNewest(
      (r) => r.base_currency.toUpperCase() === from && r.quote_currency.toUpperCase() === to,
    );
    if (direct) return { rate: direct.rate, inverse: false };

    const inverse = pickNewest(
      (r) => r.base_currency.toUpperCase() === to && r.quote_currency.toUpperCase() === from,
    );
    if (inverse) return { rate: inverse.rate, inverse: true };
    return null;
  });

  let suggestedSettleMinor = $derived.by(() => {
    if (!showFxPrompt || paidMinor <= 0 || !cachedFxEntry) return null;
    return convertMinorWithRate(
      paidMinor,
      paidCurrency,
      group.default_currency,
      cachedFxEntry.rate,
      cachedFxEntry.inverse,
    );
  });

  // Keep auto-prefilled FX suggestion synced if user adjusts amount before typing manually
  $effect(() => {
    if (!manualFxOpen || !fxAutoPrefilled || !showFxPrompt) return;
    if (suggestedSettleMinor !== null && suggestedSettleMinor > 0) {
      settleAmountInput = minorToInputString(suggestedSettleMinor, group.default_currency);
    } else if (paidMinor <= 0) {
      settleAmountInput = '';
    }
  });

  let effectiveSettleCurrency = $derived(
    hasActiveManualFx ? group.default_currency : paidCurrency,
  );
  let effectiveSettleMinor = $derived(
    hasActiveManualFx ? manualSettleMinor : paidMinor,
  );

  // One split per draft, shared by the desktop popover and the mobile composer, so closing either keeps it
  let splitConfig = $derived<SplitEditorConfig>({
    members: fullGroupMembers,
    totalMinor: effectiveSettleMinor,
    currency: effectiveSettleCurrency,
    splitType: group.default_split_type,
    splitScope: 'all_group',
    resetKey: `${group.id}-${splitResetNonce}`,
    hideBackfill,
    composer: mobileSheetOpen || isSheetDraft,
  });
  const splitEditor = new SplitEditor(() => splitConfig);
  let splitDraft = $derived(splitEditor.draft);

  // Back and Escape leave the Exact / % view for the composer before they close the sheet
  useOverlay(() => ({
    open: mobileSheetOpen && composerView === 'shares' && !containedSheet,
    onClose: leaveShares,
    busy: submitting,
  }));

  function leaveShares(): void {
    void composerRef?.returnToForm();
  }

  let impliedFxSummary = $derived.by(() => {
    if (!hasActiveManualFx || paidMinor <= 0 || manualSettleMinor <= 0) return '';
    return `${formatMinor(paidMinor, paidCurrency)} → ${formatMinor(manualSettleMinor, group.default_currency)}`;
  });

  let canSubmit = $derived(
    !submitting &&
      !uploadingReceipt &&
      title.trim().length > 0 &&
      !amountError &&
      paidMinor > 0 &&
      paidMinor <= MAX_AMOUNT_MINOR &&
      Boolean(paidByMemberId) &&
      splitDraft.isValid &&
      splitDraft.splits.length > 0 &&
      (!manualFxOpen ||
        settleAmountInput.trim() === '' ||
        (!settleAmountError &&
          manualSettleMinor > 0 &&
          manualSettleMinor <= MAX_AMOUNT_MINOR)),
  );

  function computeFxRateMicros(): number | null {
    if (!hasActiveManualFx || paidMinor <= 0 || manualSettleMinor <= 0) return null;
    const paidFactor = Math.pow(10, getCurrencyInfo(paidCurrency).decimals);
    const settleFactor = Math.pow(10, getCurrencyInfo(group.default_currency).decimals);
    const paidMajor = paidMinor / paidFactor;
    const settleMajor = manualSettleMinor / settleFactor;
    if (paidMajor <= 0) return null;
    // Rates below 0.0000005 (e.g. IRR -> KWD) round to 0 micros; send no rate rather than 0.
    const micros = Math.round((settleMajor / paidMajor) * 1_000_000);
    return micros > 0 ? micros : null;
  }

  function formatLocalDate(d: Date = new Date()): string {
    return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
  }

  async function handleSubmit(): Promise<void> {
    if (!canSubmit) return;

    const effectiveDate = defaultDate?.trim()
      ? expenseDate || resolvePreferredDate()
      : formatLocalDate();
    const payload: CreateExpensePayload = {
      title: title.trim(),
      paid_currency: paidCurrency,
      paid_amount_minor: paidMinor,
      paid_by_member_id: paidByMemberId,
      split_type: splitDraft.split_type,
      split_scope: splitDraft.split_scope,
      expense_date: effectiveDate,
      splits: splitDraft.splits,
      ...(stagedReceiptId ? { receipt_id: stagedReceiptId } : {}),
    };

    if (hasActiveManualFx) {
      payload.settle_currency = group.default_currency;
      payload.settle_amount_minor = manualSettleMinor;
      payload.fx_source = 'manual';
      payload.fx_rate_micros = computeFxRateMicros();
    } else {
      payload.settle_currency = paidCurrency;
      payload.settle_amount_minor = paidMinor;
    }

    const created = await onCreateExpense(payload);
    if (created === false) {
      return;
    }

    resetToDefaults();
    mobileSheetOpen = false;
    await tick();
    if (!forceMobile && typeof window !== 'undefined' && window.innerWidth >= 768) {
      focusInView(desktopTitleEl);
    }
  }

  function handleTitleKeydown(
    e: KeyboardEvent,
    amountTarget: HTMLInputElement | null,
  ): void {
    if (e.key !== 'Enter' || e.isComposing) return;
    e.preventDefault();
    e.stopPropagation();

    if (title.trim().length === 0) {
      return;
    }

    if (paidMinor <= 0) {
      focusInView(amountTarget);
      amountTarget?.select();
      return;
    }

    if (canSubmit) {
      void handleSubmit();
    }
  }

  function handleAmountKeydown(
    e: KeyboardEvent,
    titleTarget: HTMLInputElement | null,
  ): void {
    if (e.key !== 'Enter' || e.isComposing) return;
    e.preventDefault();
    e.stopPropagation();

    if (paidMinor <= 0) {
      return;
    }

    if (title.trim().length === 0) {
      focusInView(titleTarget);
      titleTarget?.select();
      return;
    }

    if (canSubmit) {
      void handleSubmit();
    }
  }

  function handleFormKeydown(e: KeyboardEvent): void {
    if (e.isComposing) return;
    if (
      !forceMobile &&
      !mobileSheetOpen &&
      !containedSheet &&
      !submitting &&
      !uploadingReceipt &&
      !captureModalOpen &&
      !lightboxOpen &&
      !e.metaKey &&
      !e.ctrlKey &&
      !e.altKey &&
      !e.shiftKey &&
      !e.repeat &&
      e.key.toLowerCase() === 'p'
    ) {
      const target = e.target as HTMLElement | null;
      const isTitleTyping =
        target === desktopTitleEl ||
        target === mobileTitleEl ||
        target?.tagName === 'TEXTAREA' ||
        Boolean(target?.isContentEditable);
      if (
        !isTitleTyping &&
        !document.querySelector(
          '.ps-menu, .sp-popover, .modal-backdrop, [data-lightbox-open="true"]',
        )
      ) {
        e.preventDefault();
        e.stopPropagation();
        handleReceiptSlotClick();
        return;
      }
    }
    if (e.key === 'Enter' && (e.metaKey || e.ctrlKey || !(e.target instanceof HTMLButtonElement))) {
      if (canSubmit) {
        e.preventDefault();
        void handleSubmit();
      }
    }
  }

  async function enableManualFx(): Promise<void> {
    manualFxOpen = true;
    if (
      settleAmountInput.trim() === '' &&
      suggestedSettleMinor !== null &&
      suggestedSettleMinor > 0
    ) {
      settleAmountInput = minorToInputString(suggestedSettleMinor, group.default_currency);
      fxAutoPrefilled = true;
    } else {
      fxAutoPrefilled = false;
    }
    await tick();
    const targetInput = mobileSheetOpen ? mobileFxInputEl : fxInputEl;
    targetInput?.focus({ preventScroll: true });
    if (fxAutoPrefilled) {
      targetInput?.select();
    }
  }

  function clearManualFx(): void {
    manualFxOpen = false;
    settleAmountInput = '';
    fxAutoPrefilled = false;
  }

  let composerFx = $derived<ComposerFx | null>(
    showFxPrompt
      ? {
          paidCurrency,
          settleCurrency: group.default_currency,
          isOpen: manualFxOpen,
          input: settleAmountInput,
          error: settleAmountError,
          suggestedMinor: suggestedSettleMinor,
          isEstimate: fxAutoPrefilled && hasActiveManualFx,
          onOpen: () => void enableManualFx(),
          onClear: clearManualFx,
          onInput: (value) => {
            settleAmountInput = value;
            fxAutoPrefilled = false;
          },
        }
      : null,
  );

  let sheetTitle = $derived.by(() => {
    if (composerView === 'form') return 'New expense';
    return effectiveSettleMinor > 0
      ? `Split ${formatMinor(effectiveSettleMinor, effectiveSettleCurrency)}`
      : 'Split';
  });

  let defaultSymbol = $derived(getCurrencyInfo(group.default_currency).symbol.trim());
</script>

<!-- Desktop Always-Ready Inline Composer (never mounted in the landing demo phone) -->
{#if !forceMobile}
  <!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
  <form
    class="qa-bar"
    onsubmit={(e) => {
      e.preventDefault();
      void handleSubmit();
    }}
    onkeydown={handleFormKeydown}
    onpaste={handleBarPaste}
    ondragenter={handleBarDragEnter}
    ondragover={handleBarDragOver}
    ondragleave={handleBarDragLeave}
    ondrop={handleBarDrop}
  >
    <div class="qa-main-row {amountError ? 'has-error' : ''} {barDragActive ? 'drag-active' : ''}">
      <div class="qa-title-wrap">
        <span class="qa-plus-icon" aria-hidden="true">
          <Icon name="plus" size={14} strokeWidth={2} />
        </span>
        <input
          bind:this={desktopTitleEl}
          bind:value={title}
          type="text"
          class="qa-title-input"
          placeholder="Add an expense..."
          aria-label="Expense title"
          autocomplete="off"
          onkeydown={(e) => handleTitleKeydown(e, desktopAmountEl)}
        />
        {#if !title}
          <kbd class="qa-key-hint" aria-hidden="true">C</kbd>
        {/if}
      </div>

      <div class="qa-divider" aria-hidden="true"></div>

      <div class="qa-amount-wrap">
        <PopoverSelect
          options={currencyOptions}
          value={paidCurrency}
          onSelect={handleCurrencySelect}
          compact
          ariaLabel={`Expense currency (${paidCurrency})`}
          title={`${paidCurrency} — ${getCurrencyInfo(paidCurrency).name}`}
          minWidth={168}
          class="qa-currency-trigger"
        />
        <input
          bind:this={desktopAmountEl}
          bind:value={amountInput}
          type="text"
          inputmode={getCurrencyInfo(paidCurrency).decimals === 0 ? 'numeric' : 'decimal'}
          class="qa-amount-input mono-num {amountError ? 'is-invalid' : ''}"
          placeholder={amountPlaceholder(paidCurrency)}
          aria-label="Expense amount"
          aria-invalid={amountError ? 'true' : undefined}
          aria-describedby={amountError ? desktopAmountErrorId : undefined}
          autocomplete="off"
          onkeydown={(e) => handleAmountKeydown(e, desktopTitleEl)}
        />
      </div>

      <div class="qa-paidby">
        <span class="qa-field-prefix">by</span>
        <PopoverSelect
          options={memberOptions}
          value={paidByMemberId}
          onSelect={(val) => {
            paidByMemberId = val;
          }}
          compact
          placeholder="Paid by"
          ariaLabel="Paid by member"
          minWidth={168}
        />
      </div>

      {#if !mobileSheetOpen}
        <SplitPopover
          {...splitConfig}
          editor={splitEditor}
          compact
          align="right"
          onSelectItemized={onOpenScanReceipt ? openItemsFromSplit : undefined}
        />
      {/if}

      <div class="qa-actions">
        {#if !containedSheet}
          <span class="qa-photo-wrap">
            <kbd class="qa-photo-kbd" aria-hidden="true">P</kbd>
            <ReceiptSlot
              receiptId={stagedReceiptId}
              previewUrl={stagedPreviewUrl}
              uploading={uploadingReceipt}
              disabled={submitting}
              variant="bar"
              ariaLabel={stagedReceiptId || stagedPreviewUrl
                ? 'View staged receipt'
                : 'Add receipt'}
              title={stagedReceiptId || stagedPreviewUrl
                ? 'View receipt (P)'
                : 'Add receipt (P)'}
              onclick={handleReceiptSlotClick}
            />
          </span>
        {/if}

        <button
          type="submit"
          class="btn btn-sm btn-primary qa-submit-btn"
          disabled={!canSubmit}
        >
          <span>{submitting ? 'Adding...' : 'Add'}</span>
          <span class="qa-enter-glyph" aria-hidden="true">↵</span>
        </button>
      </div>
    </div>

    <!-- Crisp Inline Amount Validation Hint -->
    {#if amountError}
      <p id={desktopAmountErrorId} class="qa-validation-hint" role="alert">
        <Icon name="alert-circle" size={11} />
        <span>{amountError}</span>
      </p>
    {/if}

    <!-- Calm, Smoothly Collapsible Manual FX Secondary Bar -->
    <div class="qa-fx-collapse {showFxPrompt ? 'open' : ''}" inert={!showFxPrompt}>
      <div class="qa-fx-clip">
        <div class="qa-fx-row">
          {#if !manualFxOpen}
            <button type="button" class="qa-fx-pill" onclick={enableManualFx}>
              <Icon name="arrow-left-right" size={11} />
              <span>Settle in {group.default_currency}?</span>
              {#if suggestedSettleMinor !== null && suggestedSettleMinor > 0}
                <span class="qa-fx-muted mono-num">
                  ≈ {formatMinor(suggestedSettleMinor, group.default_currency)} est.
                </span>
              {:else}
                <span class="qa-fx-muted">Optional conversion</span>
              {/if}
            </button>
          {:else}
            <div class="qa-fx-editor {settleAmountError ? 'has-error' : ''}">
              <span class="qa-fx-label">
                <Icon name="arrow-left-right" size={11} />
                Settle in {group.default_currency}
              </span>
              <div class="qa-fx-input-box {settleAmountError ? 'has-error' : ''}">
                <span class="qa-currency-sym">{defaultSymbol}</span>
                <input
                  bind:this={fxInputEl}
                  bind:value={settleAmountInput}
                  type="text"
                  inputmode={getCurrencyInfo(group.default_currency).decimals === 0 ? 'numeric' : 'decimal'}
                  class="qa-fx-input mono-num"
                  placeholder={amountPlaceholder(group.default_currency)}
                  aria-label="Settled amount in {group.default_currency}"
                  aria-invalid={settleAmountError ? 'true' : undefined}
                  aria-describedby={settleAmountError ? desktopFxErrorId : undefined}
                  oninput={() => {
                    fxAutoPrefilled = false;
                  }}
                />
              </div>
              {#if fxAutoPrefilled && hasActiveManualFx}
                <span
                  class="qa-fx-est"
                  title="Estimated from cached FX rate — edit freely"
                >
                  est.
                </span>
              {/if}
              {#if impliedFxSummary}
                <span class="qa-fx-preview mono-num">{impliedFxSummary}</span>
              {/if}
              <button
                type="button"
                class="qa-fx-clear"
                onclick={clearManualFx}
                title="Keep settled in {paidCurrency}"
              >
                <Icon name="x" size={11} />
                <span>Keep {paidCurrency}</span>
              </button>
            </div>
            {#if settleAmountError}
              <p id={desktopFxErrorId} class="qa-validation-hint qa-fx-error" role="alert">
                <Icon name="alert-circle" size={11} />
                <span>{settleAmountError}</span>
              </p>
            {/if}
          {/if}
        </div>
      </div>
    </div>
  </form>
{/if}

<!-- Mobile Bottom-Sheet Composer -->
{#snippet sharesFooter()}
  <SharesFooter editor={splitEditor} disabled={submitting} onDone={leaveShares} />
{/snippet}

{#snippet receiptButton()}
  <ReceiptSlot
    receiptId={stagedReceiptId}
    previewUrl={stagedPreviewUrl}
    uploading={uploadingReceipt}
    disabled={submitting}
    variant="glass"
    ariaLabel={stagedReceiptId || stagedPreviewUrl ? 'View staged receipt' : 'Add receipt'}
    title={stagedReceiptId || stagedPreviewUrl ? 'View receipt' : 'Add receipt'}
    onclick={handleReceiptSlotClick}
  />
{/snippet}

<Sheet
  open={mobileSheetOpen}
  onClose={() => (mobileSheetOpen = false)}
  label={sheetTitle}
  busy={submitting}
  contained={containedSheet}
  blocking={!containedSheet}
  autoFocus={false}
  class="qa-sheet-panel"
  footer={composerView === 'shares' ? sharesFooter : undefined}
  data-demo="qa-sheet"
  onfocusin={onSheetFocus}
>
  {#snippet header({ close })}
    <div class="qa-sheet-header">
      {#if composerView === 'shares'}
        <button
          type="button"
          class="btn-icon qa-sheet-nav"
          aria-label="Back to expense"
          disabled={submitting}
          onclick={leaveShares}
        >
          <Icon name="chevron-left" size={18} />
        </button>
      {/if}
      <h2 class="qa-sheet-title">{sheetTitle}</h2>
      <button
        type="button"
        class="btn-icon qa-sheet-nav"
        aria-label="Close"
        disabled={submitting}
        onclick={close}
      >
        <Icon name="x" size={17} />
      </button>
    </div>
  {/snippet}

  <!-- svelte-ignore a11y_no_noninteractive_element_interactions -->
  <form
    class="qa-sheet-form"
    onsubmit={(e) => {
      e.preventDefault();
      void handleSubmit();
    }}
    onkeydown={handleFormKeydown}
  >
    <CompactComposer
      bind:this={composerRef}
      bind:title
      bind:amount={amountInput}
      bind:view={composerView}
      bind:titleEl={mobileTitleEl}
      bind:amountEl={mobileAmountEl}
      bind:fxInputEl={mobileFxInputEl}
      {amountError}
      hasAmount={paidMinor > 0}
      currency={paidCurrency}
      {currencyOptions}
      onSelectCurrency={handleCurrencySelect}
      payerId={paidByMemberId}
      payerOptions={memberOptions}
      {currentMemberId}
      onSelectPayer={(id) => {
        paidByMemberId = id;
      }}
      editor={splitEditor}
      fx={composerFx}
      {canSubmit}
      {submitting}
      onTitleKeydown={(e) => handleTitleKeydown(e, mobileAmountEl)}
      onAmountKeydown={(e) => handleAmountKeydown(e, mobileTitleEl)}
      onSelectItemized={onOpenScanReceipt ? openItemsFromSplit : undefined}
      receipt={containedSheet ? undefined : receiptButton}
    />
  </form>
</Sheet>

{#if !containedSheet}
  <ReceiptCaptureModal
    open={captureModalOpen}
    title={stagedReceiptId ? 'Replace receipt' : 'Add receipt'}
    onClose={closeCapture}
    onUploaded={handleCaptureUploaded}
    onSplitByItem={onOpenScanReceipt ? splitReceiptByItem : undefined}
    onJustAttach={justAttachReceipt}
  />

  <ReceiptLightbox
    open={lightboxOpen}
    src={stagedPreviewUrl || (stagedReceiptId ? api.receipts.getImageUrl(stagedReceiptId) : null)}
    title={title.trim() || 'Receipt'}
    canEdit={!submitting && !uploadingReceipt}
    onClose={() => (lightboxOpen = false)}
    onItemize={onOpenScanReceipt && stagedReceiptId
      ? () => {
          lightboxOpen = false;
          openItemizedModal('scan', false);
        }
      : undefined}
    onReplace={() => {
      lightboxOpen = false;
      captureModalOpen = true;
    }}
    onRemove={() => {
      clearStagedReceipt();
    }}
  />
{/if}

<style>
  .qa-bar {
    box-sizing: border-box;
    width: 100%;
    max-width: 100%;
    overflow-x: hidden;
    container-type: inline-size;
    padding: 10px 22px;
    border-bottom: 1px solid var(--border-hairline);
    background: var(--bg-canvas);
    display: flex;
    flex-direction: column;
    gap: 0;
    flex-shrink: 0;
  }

  .qa-main-row {
    box-sizing: border-box;
    width: 100%;
    max-width: 100%;
    min-width: 0;
    overflow: hidden;
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
    min-height: 36px;
    padding: 3px 6px 3px 10px;
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-md);
    background: var(--bg-canvas);
    box-shadow: var(--shadow-xs);
    transition: border-color var(--dur-fast) ease, box-shadow var(--dur-fast) ease;
  }

  .qa-main-row:focus-within {
    border-color: var(--focus-ring);
    box-shadow:
      0 0 0 3px var(--focus-ring-soft),
      0 4px 16px -4px var(--focus-ring-soft);
  }

  .qa-main-row.has-error {
    border-color: var(--neg-ink);
  }

  .qa-main-row.has-error:focus-within {
    border-color: var(--neg-ink);
    box-shadow: 0 0 0 3px rgba(225, 29, 72, 0.12);
  }

  .qa-main-row.drag-active {
    border-color: var(--focus-ring);
    background: var(--bg-selected);
    box-shadow: 0 0 0 3px var(--focus-ring-soft);
  }

  .qa-amount-input.is-invalid {
    color: var(--neg-ink);
  }

  .qa-validation-hint {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    margin-top: 5px;
    padding-left: 2px;
    font-size: 11.5px;
    font-weight: 500;
    line-height: 1.3;
    color: var(--neg-ink);
  }

  .qa-title-wrap {
    flex: 1;
    min-width: 140px;
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .qa-plus-icon {
    display: inline-flex;
    color: var(--ink-muted);
    flex-shrink: 0;
  }

  .qa-title-input {
    width: 100%;
    min-width: 0;
    border: none;
    outline: none;
    background: transparent;
    font-size: 13px;
    color: var(--ink-primary);
  }

  .qa-title-input::placeholder {
    color: var(--ink-muted);
  }

  .qa-key-hint {
    flex-shrink: 0;
    opacity: 0.7;
  }

  .qa-divider {
    width: 1px;
    height: 18px;
    background: var(--border-hairline);
    flex-shrink: 0;
  }

  .qa-amount-wrap {
    display: inline-flex;
    align-items: center;
    gap: 3px;
    padding: 0 4px 0 0;
    flex-shrink: 0;
  }

  .qa-amount-wrap :global(.ps-trigger.compact.qa-currency-trigger) {
    height: 24px;
    padding: 0 4px 0 5px;
    gap: 0;
    border-radius: var(--radius-xs);
    background: transparent;
    border-color: transparent;
    color: var(--ink-muted);
    flex-shrink: 0;
  }

  .qa-amount-wrap :global(button.ps-trigger.compact.qa-currency-trigger:hover:not(:disabled)),
  .qa-amount-wrap :global(.ps-trigger.compact.qa-currency-trigger.open),
  .qa-amount-wrap :global(.ps-trigger.compact.qa-currency-trigger:focus-visible) {
    background: var(--bg-hover);
    border-color: var(--border-hairline);
    color: var(--ink-primary);
  }

  .qa-amount-wrap :global(.qa-currency-trigger .ps-label) {
    display: none;
  }

  .qa-amount-wrap :global(.qa-currency-trigger .ps-trigger-content) {
    gap: 0;
  }

  .qa-amount-wrap :global(.qa-currency-trigger .ps-trigger-badge) {
    font-family: var(--font-sans);
    font-size: 12px;
    font-weight: 500;
    color: inherit;
    letter-spacing: -0.01em;
  }

  .qa-amount-wrap :global(.qa-currency-trigger .ps-chevron) {
    width: 0;
    margin-left: 0;
    overflow: hidden;
    justify-content: center;
    opacity: 0;
    transition:
      width var(--dur-fast) ease,
      margin-left var(--dur-fast) ease,
      opacity var(--dur-fast) ease,
      transform var(--dur-fast) ease,
      color var(--dur-fast) ease;
  }

  .qa-amount-wrap :global(.qa-currency-trigger:hover:not(:disabled) .ps-chevron),
  .qa-amount-wrap :global(.qa-currency-trigger:focus-visible .ps-chevron),
  .qa-amount-wrap :global(.qa-currency-trigger.open .ps-chevron) {
    width: 10px;
    margin-left: 2px;
    opacity: 0.85;
    color: var(--ink-secondary);
  }

  .qa-currency-sym {
    font-size: 12px;
    color: var(--ink-muted);
    flex-shrink: 0;
  }

  .qa-amount-input {
    width: 100%;
    min-width: 0;
    border: none;
    outline: none;
    background: transparent;
    text-align: left;
    font-size: 13px;
    font-weight: 500;
    color: var(--ink-primary);
  }

  .qa-amount-wrap .qa-amount-input {
    width: 74px;
  }

  .qa-amount-input::placeholder {
    color: var(--ink-muted);
    font-weight: 400;
  }

  .qa-paidby {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    flex-shrink: 0;
    min-width: 0;
  }

  .qa-paidby :global(.ps-trigger) {
    max-width: 132px;
  }

  .qa-field-prefix {
    font-size: 11.5px;
    color: var(--ink-muted);
  }

  .qa-actions {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    flex-shrink: 0;
    margin-left: auto;
  }

  .qa-photo-wrap {
    display: inline-flex;
    align-items: center;
    flex-shrink: 0;
  }

  .qa-photo-kbd {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 16px;
    max-width: 0;
    min-width: 0;
    height: 16px;
    padding: 0;
    margin-right: 0;
    font-family: var(--font-mono);
    font-size: 9.5px;
    font-weight: 500;
    line-height: 1;
    color: var(--ink-muted);
    background: var(--bg-canvas);
    border: none;
    border-radius: 3px;
    box-shadow: inset 0 0 0 1px var(--border-hairline);
    overflow: hidden;
    flex-shrink: 0;
    opacity: 0;
    transform: scale(0.88);
    transform-origin: center;
    pointer-events: none;
    user-select: none;
    transition:
      max-width 170ms cubic-bezier(0.16, 1, 0.3, 1),
      margin-right 170ms cubic-bezier(0.16, 1, 0.3, 1),
      opacity 170ms cubic-bezier(0.16, 1, 0.3, 1),
      transform 170ms cubic-bezier(0.16, 1, 0.3, 1);
  }

  .qa-bar:focus-within:not(:has(.qa-title-input:focus)):not(:has(.ps-trigger.open)) .qa-photo-kbd {
    max-width: 16px;
    margin-right: 4px;
    opacity: 1;
    transform: scale(1);
  }

  @media (hover: none), (pointer: coarse) {
    .qa-photo-kbd {
      display: none;
    }
  }

  .qa-submit-btn {
    flex-shrink: 0;
    gap: 4px;
  }

  @container (max-width: 660px) {
    .qa-main-row {
      padding: 4px 6px 4px 9px;
      gap: 6px;
    }

    .qa-title-wrap {
      min-width: 110px;
    }

    .qa-amount-wrap .qa-amount-input {
      width: 62px;
    }

    .qa-paidby :global(.ps-trigger) {
      max-width: 112px;
    }
  }

  @container (max-width: 520px) {
    .qa-main-row {
      padding: 6px 8px;
      row-gap: 6px;
    }

    .qa-title-wrap {
      flex: 1 1 150px;
      min-width: 110px;
    }

    .qa-divider {
      display: none;
    }
  }

  .qa-enter-glyph {
    font-size: 11px;
    opacity: 0.65;
  }

  /* Calm, Smoothly Collapsible Manual FX Bar */
  .qa-fx-collapse {
    display: grid;
    grid-template-rows: 0fr;
    opacity: 0;
    visibility: hidden;
    transition:
      grid-template-rows var(--dur-normal) var(--ease-out),
      opacity var(--dur-fast) ease,
      visibility 0s var(--dur-normal);
  }

  .qa-fx-collapse.open {
    grid-template-rows: 1fr;
    opacity: 1;
    visibility: visible;
    transition:
      grid-template-rows var(--dur-normal) var(--ease-out),
      opacity var(--dur-normal) ease,
      visibility 0s;
  }

  .qa-fx-clip {
    overflow: hidden;
    min-height: 0;
  }

  .qa-fx-row {
    display: flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
    padding: 6px 0 0 2px;
  }

  .qa-fx-pill {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 22px;
    padding: 0 8px;
    border-radius: var(--radius-full);
    border: 1px solid var(--border-hairline);
    background: var(--bg-sidebar);
    color: var(--ink-secondary);
    font-size: 11px;
    font-weight: 500;
    transition:
      background var(--dur-fast) ease,
      border-color var(--dur-fast) ease,
      color var(--dur-fast) ease;
  }

  .qa-fx-pill:hover {
    background: var(--bg-hover);
    border-color: var(--border-strong);
    color: var(--ink-primary);
  }

  .qa-fx-muted {
    color: var(--ink-muted);
    font-weight: 400;
  }

  .qa-fx-editor {
    display: inline-flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
    padding: 2px 7px;
    min-height: 26px;
    border-radius: var(--radius-sm);
    background: var(--bg-sidebar);
    border: 1px solid var(--border-hairline);
    font-size: 11.5px;
  }

  .qa-fx-editor.has-error {
    border-color: var(--neg-border);
  }

  .qa-fx-label {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    color: var(--ink-secondary);
    font-weight: 500;
  }

  .qa-fx-input-box {
    display: inline-flex;
    align-items: center;
    gap: 3px;
    height: 22px;
    padding: 0 6px;
    width: 92px;
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-xs);
    background: var(--bg-canvas);
  }

  .qa-fx-input-box:focus-within {
    border-color: var(--focus-ring);
    box-shadow: 0 0 0 2px var(--focus-ring-soft);
  }

  .qa-fx-input-box.has-error {
    border-color: var(--neg-ink);
  }

  .qa-fx-input-box.has-error:focus-within {
    box-shadow: 0 0 0 2px rgba(225, 29, 72, 0.14);
  }

  .qa-fx-input {
    width: 100%;
    min-width: 0;
    border: none;
    outline: none;
    background: transparent;
    text-align: right;
    font-size: 11.5px;
    color: var(--ink-primary);
  }

  .qa-fx-est {
    display: inline-flex;
    align-items: center;
    height: 16px;
    padding: 0 5px;
    border-radius: var(--radius-full);
    background: var(--bg-subtle);
    border: 1px solid var(--border-hairline);
    font-size: 10px;
    font-weight: 500;
    color: var(--ink-muted);
    letter-spacing: 0.01em;
    line-height: 1;
  }

  .qa-fx-preview {
    font-size: 11px;
    color: var(--pos-ink);
    font-weight: 500;
  }

  .qa-fx-error {
    margin-top: 0;
  }

  .qa-fx-clear {
    display: inline-flex;
    align-items: center;
    gap: 3px;
    font-size: 11px;
    color: var(--ink-muted);
    padding: 2px 5px;
    border-radius: var(--radius-xs);
  }

  .qa-fx-clear:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  /* Mobile Sheet */
  @media (max-width: 767px) {
    .qa-bar {
      display: none;
    }
  }

  .qa-sheet-header {
    display: flex;
    align-items: center;
    height: 44px;
    padding: 0 6px 0 16px;
  }

  .qa-sheet-header:has(.qa-sheet-nav:first-child) {
    padding-left: 4px;
  }

  .qa-sheet-nav {
    flex: none;
    width: 44px;
    height: 44px;
  }

  .qa-sheet-title {
    flex: 1;
    min-width: 0;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
    font-size: 16px;
    font-weight: 600;
    letter-spacing: -0.015em;
  }

  /* The composer sets its own side padding, and its choices scroll while Add stays put */
  :global(.sheet-panel.qa-sheet-panel [data-sheet-body]) {
    display: flex;
    flex-direction: column;
    padding-top: 0;
    padding-inline: 0;
  }

  :global(.sheet-panel.qa-sheet-panel [data-sheet-body]:has(.cc-choices)) {
    background: var(--bg-sidebar);
  }

  .qa-sheet-form {
    display: contents;
  }

  @media (prefers-reduced-motion: reduce) {
    .qa-amount-wrap :global(.qa-currency-trigger .ps-chevron),
    .qa-fx-collapse {
      transition: none;
    }
  }
</style>
