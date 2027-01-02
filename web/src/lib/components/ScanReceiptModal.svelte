<script lang="ts">
  import { untrack } from 'svelte';
  import { MediaQuery } from 'svelte/reactivity';
  import GlassButton from './glass/GlassButton.svelte';
  import Icon from './Icon.svelte';
  import Modal from './Modal.svelte';
  import PhoneHandoffPanel from './PhoneHandoffPanel.svelte';
  import PopoverSelect, { type PopoverSelectOption } from './PopoverSelect.svelte';
  import ReceiptLightbox from './ReceiptLightbox.svelte';
  import WebcamCapture, { requestWebcamStream } from './WebcamCapture.svelte';
  import { api, APIError } from '../api/client';
  import {
    CURRENCY_LIST,
    MAX_AMOUNT_MINOR,
    formatMinor,
    getCurrencyInfo,
    isSupportedCurrency,
    minorToInputString,
    normalizeAmountInputForCurrency,
    parseAmountInput,
    amountPlaceholder,
  } from '../currency';
  import { compressReceiptImage } from '../imageCompress';
  import { hasSentScanPhoto, rememberScanPhotoSent } from '../scanNote';
  import { resolveGroupEmoji } from '../groupEmoji';
  import { MAX_ITEM_QUANTITY, MAX_ITEMS_PER_EXPENSE } from '../itemized';
  import { extractErrorMessage } from '../stores/app.svelte';
  import { toast } from '../stores/toast.svelte';
  import type {
    CreateItemizedExpenseInput,
    CreateReceiptFirstExpenseInput,
    CreateReceiptFirstResponse,
    ExpenseItemInput,
    Group,
    GroupMember,
    ReceiptDiscrepancy,
    ReceiptScanResponse,
  } from '../types';
  import { focusInView } from '../focusInView';

  export interface ScanReceiptOpenOptions {
    initialTab?: 'scan' | 'manual';
    title?: string;
    currency?: string;
    paidByMemberId?: string;
    /** Already-uploaded unattached receipt staged in the composer; triggers AI extraction on open. */
    receiptId?: string;
    previewUrl?: string;
    fromQuickAdd?: boolean;
    /** Itemizing the expense being composed: its group is already chosen, so don't ask for it again. */
    fromComposer?: boolean;
    /** Opened from the phone composer sheet, which Back returns to. */
    backToComposer?: boolean;
    /** Set by camera buttons only: launch the camera once the AI note has been seen. */
    camera?: boolean;
  }

  interface Props {
    open: boolean;
    initialTab?: 'scan' | 'manual';
    initialTitle?: string;
    initialCurrency?: string;
    initialPaidByMemberId?: string;
    initialReceiptId?: string;
    initialPreviewUrl?: string;
    groups: Group[];
    activeGroup: Group | null;
    activeMembers: GroupMember[];
    currentUserId: string | null;
    /** The expense being composed is in `activeGroup`: hide the group picker unless the user moves it elsewhere. */
    groupChosen?: boolean;
    onClose: () => void;
    /** Return to the composer this was opened from: a ‹ in the header, and browser Back. */
    onBack?: () => void;
    onCreated: (result: CreateReceiptFirstResponse) => void | Promise<void>;
  }

  interface DraftLineItem {
    key: string;
    description: string;
    qty: string;
    amount: string;
  }

  const NEW_GROUP_VALUE = '__new__';
  const MATH_DISCREPANCY_CODES = new Set([
    'SUBTOTAL_MISMATCH',
    'TOTAL_MISMATCH',
    'ITEM_PRICE_MISMATCH',
    'INVALID_AMOUNT_FIELD',
    'NEGATIVE_COMPUTED_TOTAL',
    'NO_ITEMS_EXTRACTED',
  ]);

  function generateIdempotencyKey(): string {
    if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
      return `srm-${crypto.randomUUID()}`;
    }
    return `srm-${Date.now()}-${Math.random().toString(36).slice(2, 12)}`;
  }

  let {
    open,
    initialTab = 'scan',
    initialTitle = '',
    initialCurrency,
    initialPaidByMemberId,
    initialReceiptId,
    initialPreviewUrl,
    groups,
    activeGroup,
    activeMembers,
    currentUserId,
    groupChosen = false,
    onClose,
    onBack,
    onCreated,
  }: Props = $props();

  const phoneLayout = new MediaQuery('max-width: 767px');

  let tab = $state<'scan' | 'manual'>('scan');
  let scanComplete = $state(false);
  let rescanningView = $state(false);
  let scanning = $state(false);
  let dragActive = $state(false);
  let scanError = $state<string | null>(null);
  let scanUnavailable = $state(false);
  let scanProvider = $state<string | null>(null);
  let pendingAttempt = $state<{ file: File; skipCompression: boolean } | null>(null);

  let receiptId = $state<string | null>(null);
  let previewUrl = $state<string | null>(null);
  let ownsPreviewUrl = false;
  let previewExpanded = $state(false);
  let lightboxOpen = $state(false);
  let discrepancies = $state<ReceiptDiscrepancy[]>([]);
  let extractedTotalMinor = $state<number | null>(null);
  let extractedSubtotalMinor = $state<number | null>(null);

  // Destination group & fields
  let destinationGroupId = $state<string>(NEW_GROUP_VALUE);
  let newGroupName = $state('');
  let newGroupNameTouched = $state(false);
  let pendingFriends = $state<string[]>([]);
  let friendDraftInput = $state('');
  let friendInputEl = $state<HTMLInputElement | null>(null);
  let targetMembers = $state<GroupMember[]>([]);
  let loadingMembers = $state(false);

  let title = $state('');
  let expenseDate = $state('');
  let currency = $state('USD');
  let scanCurrency = $state<string | null>(null);
  let detectedCurrency = $state<string | null>(null);
  let paidByMemberId = $state('');
  let taxInput = $state('');
  let tipInput = $state('');
  let feeInput = $state('');
  let discountInput = $state('');
  let items = $state<DraftLineItem[]>([]);

  let openedWith = $state({ title: '', expenseDate: '' });
  let borrowedPreviewUrl = $state<string | null>(null);

  // A photo chosen in this modal, or anything typed. Borrowed staged previews from the composer stay in the composer on Back.
  let dirty = $derived(
    Boolean(previewUrl && previewUrl !== borrowedPreviewUrl) ||
      items.some((row) => row.description.trim() || row.amount.trim() || row.qty.trim() !== '1') ||
      [taxInput, tipInput, feeInput, discountInput, friendDraftInput].some((text) => text.trim()) ||
      pendingFriends.length > 0 ||
      newGroupNameTouched ||
      title.trim() !== openedWith.title ||
      expenseDate !== openedWith.expenseDate,
  );

  let submitting = $state(false);
  let submitError = $state<string | null>(null);

  let fileInputEl = $state<HTMLInputElement | null>(null);
  let cameraInputEl = $state<HTMLInputElement | null>(null);

  let captureMode = $state<'none' | 'phone' | 'webcam'>('none');
  let webcamStream = $state<MediaStream | null>(null);
  let cameraStarting = $state(false);
  let cameraError = $state<string | null>(null);
  let cameraRequestSeq = 0;

  let nextItemKey = 1;
  let memberFetchSeq = 0;
  let scanSeq = 0;
  let scanAbortController: AbortController | null = null;
  let draftIdempotencyKey = '';

  function abortPendingScan(): void {
    scanSeq += 1;
    if (scanAbortController) {
      scanAbortController.abort();
      scanAbortController = null;
    }
  }

  function makeItem(description = '', qty = '1', amount = ''): DraftLineItem {
    return {
      key: `li-${nextItemKey++}`,
      description,
      qty,
      amount,
    };
  }

  function parseDiscreteQuantity(raw: string): number | null {
    const trimmed = raw.trim();
    if (!trimmed) return 1;
    if (!/^\d+$/.test(trimmed)) return null;
    const n = Number.parseInt(trimmed, 10);
    if (!Number.isSafeInteger(n) || n < 1 || n > MAX_ITEM_QUANTITY) return null;
    return n;
  }

  function todayISO(): string {
    const d = new Date();
    return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
  }

  function formatShortMonthDay(iso: string): string {
    const parts = iso.slice(0, 10).split('-').map(Number);
    if (parts.length !== 3 || parts.some(Number.isNaN)) {
      return new Date().toLocaleDateString('en-US', { month: 'short', day: 'numeric' });
    }
    return new Date(parts[0], parts[1] - 1, parts[2]).toLocaleDateString('en-US', {
      month: 'short',
      day: 'numeric',
    });
  }

  function defaultGroupNameFor(merchant: string, isoDate: string): string {
    const base = merchant.trim() || 'Dinner';
    return `${base} — ${formatShortMonthDay(isoDate)}`;
  }

  function revokePreview(): void {
    if (ownsPreviewUrl && previewUrl && previewUrl.startsWith('blob:')) {
      URL.revokeObjectURL(previewUrl);
    }
    ownsPreviewUrl = false;
    previewUrl = null;
  }

  function stopCapture(): void {
    cameraRequestSeq++;
    if (webcamStream) {
      for (const track of webcamStream.getTracks()) {
        track.stop();
      }
      webcamStream = null;
    }
    captureMode = 'none';
    cameraStarting = false;
  }

  function isMobileCameraDevice(): boolean {
    if (typeof window === 'undefined' || typeof navigator === 'undefined') return false;
    return (
      window.matchMedia('(pointer: coarse)').matches &&
      /Android|iPhone|iPad|iPod/i.test(navigator.userAgent)
    );
  }

  // Browsers only open the camera from inside a user gesture, so call this
  // synchronously from the tap. The input it clicks lives outside <Modal>.
  export function launchCamera(): void {
    if (phoneLayout.current && isMobileCameraDevice() && hasSentScanPhoto()) {
      cameraInputEl?.click();
    }
  }

  function handleTakePhotoClick(): void {
    cameraError = null;
    scanError = null;
    if (isMobileCameraDevice() || phoneLayout.current) {
      cameraInputEl?.click();
      return;
    }
    captureMode = 'phone';
  }

  async function startDesktopWebcam(): Promise<void> {
    cameraError = null;
    scanError = null;
    const seq = ++cameraRequestSeq;
    cameraStarting = true;

    try {
      const stream = await requestWebcamStream();
      if (!open || seq !== cameraRequestSeq || (tab !== 'scan' && !rescanningView)) {
        for (const track of stream.getTracks()) {
          track.stop();
        }
        return;
      }
      if (webcamStream) {
        for (const track of webcamStream.getTracks()) {
          track.stop();
        }
      }
      webcamStream = stream;
      captureMode = 'webcam';
    } catch (err) {
      if (seq === cameraRequestSeq) {
        cameraError =
          err instanceof Error
            ? err.message
            : 'Camera unavailable or permission denied — try your phone or choose a photo instead';
      }
    } finally {
      if (seq === cameraRequestSeq) {
        cameraStarting = false;
      }
    }
  }

  function normalizeAllowedCurrencies(group: Group): string[] {
    const raw =
      group.available_currencies && group.available_currencies.length > 0
        ? group.available_currencies
        : [group.default_currency];
    const unique = Array.from(new Set(raw.map((c) => c.trim().toUpperCase()).filter(Boolean)));
    return unique.length > 0 ? unique : ['USD'];
  }

  function defaultCurrencyForGroup(group: Group, allowed = normalizeAllowedCurrencies(group)): string {
    const def = (group.default_currency || '').trim().toUpperCase();
    return (def && allowed.includes(def) ? def : allowed[0]) || 'USD';
  }
  function resolveInitialCurrency(): string {
    const requested = initialCurrency?.trim().toUpperCase();
    if (activeGroup) {
      const allowed = normalizeAllowedCurrencies(activeGroup);
      if (requested && allowed.includes(requested)) {
        return requested;
      }
      return defaultCurrencyForGroup(activeGroup, allowed);
    }
    if (requested && isSupportedCurrency(requested)) {
      return requested;
    }
    return 'USD';
  }

  function handleCurrencyChange(nextCurrency: string): void {
    const normalizedCode = nextCurrency.trim().toUpperCase();
    if (!normalizedCode || normalizedCode === currency) return;
    currency = normalizedCode;
    items = items.map((row) => {
      const nextAmount = normalizeAmountInputForCurrency(row.amount, normalizedCode);
      return nextAmount === row.amount ? row : { ...row, amount: nextAmount };
    });
    taxInput = normalizeAmountInputForCurrency(taxInput, normalizedCode);
    tipInput = normalizeAmountInputForCurrency(tipInput, normalizedCode);
    feeInput = normalizeAmountInputForCurrency(feeInput, normalizedCode);
    discountInput = normalizeAmountInputForCurrency(discountInput, normalizedCode);
  }

  function resolveInitialPaidByMemberId(): string {
    if (!activeGroup) return '';
    const fullMembers = activeMembers.filter((m) => m.access_scope !== 'expense_only');
    if (
      initialPaidByMemberId &&
      fullMembers.some((m) => m.id === initialPaidByMemberId)
    ) {
      return initialPaidByMemberId;
    }
    const me = fullMembers.find((m) => m.user_id === currentUserId);
    return me?.id ?? fullMembers[0]?.id ?? '';
  }

  function resetModalState(): void {
    abortPendingScan();
    stopCapture();
    revokePreview();
    draftIdempotencyKey = generateIdempotencyKey();
    tab = initialTab;
    scanComplete = false;
    rescanningView = false;
    scanning = false;
    dragActive = false;
    scanError = null;
    scanUnavailable = false;
    scanProvider = null;
    pendingAttempt = null;
    cameraError = null;
    receiptId = null;
    previewExpanded = false;
    lightboxOpen = false;
    discrepancies = [];
    extractedTotalMinor = null;
    extractedSubtotalMinor = null;

    destinationGroupId = activeGroup ? activeGroup.id : NEW_GROUP_VALUE;
    const today = todayISO();
    expenseDate = today;
    title = initialTitle?.trim() ?? '';
    openedWith = { title, expenseDate };
    newGroupName = defaultGroupNameFor(title, today);
    newGroupNameTouched = false;
    pendingFriends = [];
    friendDraftInput = '';
    currency = resolveInitialCurrency();
    scanCurrency = null;
    detectedCurrency = null;
    paidByMemberId = resolveInitialPaidByMemberId();
    taxInput = '';
    tipInput = '';
    feeInput = '';
    discountInput = '';
    items = [makeItem()];
    submitting = false;
    submitError = null;

    if (initialReceiptId) {
      const stagedUrl = initialPreviewUrl || api.receipts.getImageUrl(initialReceiptId);
      receiptId = initialReceiptId;
      previewUrl = stagedUrl;
      borrowedPreviewUrl = stagedUrl;
      ownsPreviewUrl = false;
      tab = 'scan';
      void extractStagedReceipt(initialReceiptId);
    } else {
      borrowedPreviewUrl = null;
    }
  }

  let wasOpen = false;
  $effect(() => {
    if (open && !wasOpen) {
      wasOpen = true;
      resetModalState();
    } else if (!open && wasOpen) {
      wasOpen = false;
      abortPendingScan();
      stopCapture();
      revokePreview();
    }
  });

  // Guarantee capture sessions stop and pending scans abort cleanly if modal unmounts
  $effect(() => {
    return () => {
      abortPendingScan();
      stopCapture();
      revokePreview();
    };
  });

  // Keep target group members & allowed currency synchronized when destination group changes
  let selectedGroup = $derived<Group | null>(
    destinationGroupId === NEW_GROUP_VALUE
      ? null
      : (groups.find((g) => g.id === destinationGroupId) ?? null),
  );

  $effect(() => {
    if (!open) return;
    if (destinationGroupId === NEW_GROUP_VALUE) {
      targetMembers = [];
      paidByMemberId = '';
      return;
    }

    if (activeGroup && destinationGroupId === activeGroup.id) {
      const fullMembers = activeMembers.filter((m) => m.access_scope !== 'expense_only');
      targetMembers = fullMembers;
      const me = fullMembers.find((m) => m.user_id === currentUserId);
      if (!paidByMemberId || !fullMembers.some((m) => m.id === paidByMemberId)) {
        paidByMemberId = me?.id ?? fullMembers[0]?.id ?? '';
      }
      return;
    }

    const seq = ++memberFetchSeq;
    const gid = destinationGroupId;
    loadingMembers = true;
    api.members
      .list(gid)
      .then((res) => {
        if (seq !== memberFetchSeq || destinationGroupId !== gid) return;
        const fullMembers = res.members.filter((m) => m.access_scope !== 'expense_only');
        targetMembers = fullMembers;
        const me = fullMembers.find((m) => m.user_id === currentUserId);
        paidByMemberId = me?.id ?? fullMembers[0]?.id ?? '';
      })
      .catch(() => {
        if (seq === memberFetchSeq) {
          targetMembers = [];
          paidByMemberId = '';
        }
      })
      .finally(() => {
        if (seq === memberFetchSeq) loadingMembers = false;
      });
  });

  // Keep currency compatible whenever destination group changes
  $effect(() => {
    if (!open || !selectedGroup) return;

    const allowed = normalizeAllowedCurrencies(selectedGroup);
    if (!allowed.includes(currency)) {
      const nextCurrency = defaultCurrencyForGroup(selectedGroup, allowed);
      untrack(() => handleCurrencyChange(nextCurrency));
    }
  });

  // Keep auto-suggested group name updated until user edits it manually
  $effect(() => {
    if (!newGroupNameTouched) {
      newGroupName = defaultGroupNameFor(title, expenseDate);
    }
  });

  // A currency mismatch can still move the receipt to another group, and then the picker shows what happened
  let showGroupPicker = $derived(!(groupChosen && activeGroup && destinationGroupId === activeGroup.id));

  let groupOptions = $derived<PopoverSelectOption[]>([
    {
      value: NEW_GROUP_VALUE,
      label: '+ Create new group',
      sublabel: 'Start a fresh group from this receipt',
    },
    ...groups.map((g) => ({
      value: g.id,
      label: g.name,
      sublabel: g.status === 'archived' ? 'Archived' : undefined,
      badge: g.default_currency,
      emoji: resolveGroupEmoji(g),
    })),
  ]);

  let allowedCurrencyCodes = $derived.by(() => {
    if (selectedGroup) {
      return normalizeAllowedCurrencies(selectedGroup);
    }
    return CURRENCY_LIST.map((c) => c.code);
  });

  let currencyOptions = $derived<PopoverSelectOption[]>(
    allowedCurrencyCodes.map((code) => {
      const info = getCurrencyInfo(code);
      const sym = info.symbol.trim();
      return {
        value: info.code,
        label: info.code,
        sublabel: info.name,
        badge: sym !== info.code ? sym : undefined,
      };
    }),
  );

  let memberOptions = $derived<PopoverSelectOption[]>(
    targetMembers.map((m) => ({
      value: m.id,
      label: m.user_id && m.user_id === currentUserId ? `${m.display_name} (you)` : m.display_name,
      sublabel: m.user_id ? undefined : 'Unclaimed',
    })),
  );

  let compatibleGroupsForDetected = $derived.by(() => {
    if (!detectedCurrency) return [];
    const target = detectedCurrency;
    return groups.filter(
      (g) =>
        g.status !== 'archived' &&
        g.id !== selectedGroup?.id &&
        normalizeAllowedCurrencies(g).includes(target),
    );
  });

  let currencyInfo = $derived(getCurrencyInfo(currency));
  let currencySymbol = $derived(currencyInfo.symbol.trim());
  let currencyDecimals = $derived(currencyInfo.decimals);
  let amountInputMode = $derived<'numeric' | 'decimal'>(
    currencyDecimals === 0 ? 'numeric' : 'decimal',
  );

  let showDetectedCurrencyNote = $derived(
    Boolean(detectedCurrency && detectedCurrency !== currency),
  );
  let detectedCurrencyDecimalsDiffer = $derived(
    Boolean(detectedCurrency && getCurrencyInfo(detectedCurrency).decimals !== currencyDecimals),
  );
  let scanSameDecimals = $derived(
    !scanCurrency || getCurrencyInfo(scanCurrency).decimals === currencyDecimals,
  );
  let discrepancyFooterCurrency = $derived(scanCurrency ?? currency);
  let discrepancyFooterDiffers = $derived(Boolean(scanCurrency && scanCurrency !== currency));

  // Live exact-integer totals & per-row validation
  let parsedItems = $derived.by(() => {
    const valid: ExpenseItemInput[] = [];
    const rowErrors: Array<{
      qtyError: string | null;
      amountError: string | null;
      message: string | null;
    }> = [];
    let subtotal = 0;
    let invalidRowCount = 0;
    let firstDecimalError: string | null = null;

    for (const row of items) {
      const desc = row.description.trim();
      const rawAmount = row.amount.trim();
      const hasAny = desc !== '' || rawAmount !== '';

      const qty = parseDiscreteQuantity(row.qty);
      const qtyError =
        hasAny && qty === null ? `Quantity must be 1–${MAX_ITEM_QUANTITY}` : null;
      const amountParsed =
        rawAmount !== '' ? parseAmountInput(row.amount, currency) : null;
      const amountError = amountParsed?.errorMessage ?? null;

      rowErrors.push({ qtyError, amountError, message: amountError ?? qtyError });

      if (!hasAny) continue;

      if (!firstDecimalError && amountParsed?.errorCode === 'excess_decimals') {
        firstDecimalError = amountParsed.errorMessage;
      }

      if (!desc || qty === null || amountParsed === null || amountParsed.minor === null) {
        invalidRowCount++;
        continue;
      }
      subtotal += amountParsed.minor;
      valid.push({
        description: desc,
        quantity: qty,
        amount_minor: amountParsed.minor,
      });
    }

    return { valid, subtotal, invalidRowCount, rowErrors, firstDecimalError };
  });

  let parsedTax = $derived(parseAmountInput(taxInput, currency, { allowBlank: true }));
  let parsedTip = $derived(parseAmountInput(tipInput, currency, { allowBlank: true }));
  let parsedFee = $derived(parseAmountInput(feeInput, currency, { allowBlank: true }));
  let parsedDiscount = $derived(parseAmountInput(discountInput, currency, { allowBlank: true }));

  let taxError = $derived(parsedTax.errorMessage);
  let tipError = $derived(parsedTip.errorMessage);
  let feeError = $derived(parsedFee.errorMessage);
  let discountError = $derived(parsedDiscount.errorMessage);

  let firstExtraDecimalError = $derived(
    [parsedTax, parsedTip, parsedFee, parsedDiscount].find(
      (r) => r.errorCode === 'excess_decimals',
    )?.errorMessage ?? null,
  );

  let extrasValid = $derived(
    parsedTax.minor !== null &&
      parsedTip.minor !== null &&
      parsedFee.minor !== null &&
      parsedDiscount.minor !== null,
  );

  let parsedTaxMinor = $derived(parsedTax.minor ?? 0);
  let parsedTipMinor = $derived(parsedTip.minor ?? 0);
  let parsedFeeMinor = $derived(parsedFee.minor ?? 0);
  let parsedDiscountMinor = $derived(parsedDiscount.minor ?? 0);

  let computedTotalMinor = $derived(
    extrasValid
      ? parsedItems.subtotal +
          parsedTaxMinor +
          parsedTipMinor +
          parsedFeeMinor -
          parsedDiscountMinor
      : 0,
  );

  let visibleDiscrepancies = $derived.by(() =>
    discrepancies.filter((disc) => {
      if (disc.code === 'MISSING_CURRENCY' && selectedGroup !== null) {
        return false;
      }
      if (
        disc.code === 'SUBTOTAL_MISMATCH' &&
        scanSameDecimals &&
        parsedItems.invalidRowCount === 0 &&
        extractedSubtotalMinor !== null &&
        parsedItems.subtotal === extractedSubtotalMinor
      ) {
        return false;
      }
      if (
        disc.code === 'TOTAL_MISMATCH' &&
        scanSameDecimals &&
        parsedItems.invalidRowCount === 0 &&
        extrasValid &&
        extractedTotalMinor !== null &&
        (computedTotalMinor === extractedTotalMinor ||
          (parsedTipMinor > 0 && computedTotalMinor - parsedTipMinor === extractedTotalMinor))
      ) {
        return false;
      }
      return true;
    }),
  );

  let hasMathDiscrepancy = $derived(
    visibleDiscrepancies.some((d) => MATH_DISCREPANCY_CODES.has(d.code)),
  );

  let showScanStep = $derived((tab === 'scan' && !scanComplete) || rescanningView);

  let showReviewForm = $derived((tab === 'manual' || scanComplete) && !rescanningView);

  let tooManyItems = $derived(parsedItems.valid.length > MAX_ITEMS_PER_EXPENSE);

  let saveDisabledReason = $derived.by<string | null>(() => {
    if (!showReviewForm || scanning || submitting || captureMode !== 'none') return null;
    if (destinationGroupId === NEW_GROUP_VALUE && newGroupName.trim().length === 0) {
      return 'Enter a name for the new group.';
    }
    if (destinationGroupId !== NEW_GROUP_VALUE && !paidByMemberId) {
      return 'Select who paid for this expense.';
    }
    if (title.trim().length === 0) {
      return 'Enter an expense title.';
    }
    if (tooManyItems) {
      return `Maximum ${MAX_ITEMS_PER_EXPENSE} line items per expense.`;
    }
    if (parsedItems.invalidRowCount > 0) {
      if (parsedItems.firstDecimalError) {
        return `${parsedItems.firstDecimalError} on highlighted line items.`;
      }
      return `Each line item needs a description, quantity (1–${MAX_ITEM_QUANTITY}), and valid amount.`;
    }
    if (parsedItems.valid.length === 0) {
      return 'Add at least one line item.';
    }
    if (!extrasValid) {
      if (firstExtraDecimalError) {
        return `${firstExtraDecimalError} in tax, tip, fees, or discount.`;
      }
      return 'Enter valid amounts for tax, tip, fees, and discount.';
    }
    if (computedTotalMinor <= 0) {
      return `Total must be greater than ${formatMinor(0, currency)}.`;
    }
    if (computedTotalMinor > MAX_AMOUNT_MINOR) {
      return 'Total amount exceeds the maximum supported value.';
    }
    return null;
  });

  let canSubmit = $derived(
    showReviewForm &&
      !scanning &&
      !submitting &&
      captureMode === 'none' &&
      saveDisabledReason === null,
  );

  function applyScanResponse(scanRes: ReceiptScanResponse, isRescan: boolean): void {
    receiptId = scanRes.receipt_id || receiptId || null;
    scanProvider = scanRes.provider || null;
    const nextDiscrepancies = scanRes.discrepancies ?? scanRes.extraction?.discrepancies ?? [];
    discrepancies = nextDiscrepancies;

    const ext = scanRes.extraction;
    if (ext) {
      const rawExtCurrency = (ext.currency || '').trim().toUpperCase();
      const validScanCurrency = isSupportedCurrency(rawExtCurrency) ? rawExtCurrency : null;
      scanCurrency = validScanCurrency;

      let validDetected: string | null = null;
      if (ext.detected_currency !== undefined) {
        const rawDetected = (ext.detected_currency || '').trim().toUpperCase();
        if (isSupportedCurrency(rawDetected)) {
          validDetected = rawDetected;
        }
      } else if (
        validScanCurrency &&
        !nextDiscrepancies.some(
          (d) => d.code === 'MISSING_CURRENCY' || d.code === 'UNSUPPORTED_CURRENCY',
        )
      ) {
        validDetected = validScanCurrency;
      }
      detectedCurrency = validDetected;

      // Format scanned minor units using the backend's parse currency FIRST so we
      // preserve the exact printed face-value strings (never re-scaling by 100x).
      const scanFormatCurrency = validScanCurrency ?? currency;

      // Choose the modal's single receipt currency:
      // - Existing group: always keep/default to the group's currency (never auto-switch).
      // - New group (Receipt-First): default to detectedCurrency when explicitly detected.
      let targetCurrency = currency;
      if (selectedGroup) {
        const allowed = normalizeAllowedCurrencies(selectedGroup);
        if (!allowed.includes(targetCurrency)) {
          targetCurrency = defaultCurrencyForGroup(selectedGroup, allowed);
        }
      } else if (validDetected) {
        targetCurrency = validDetected;
      }
      currency = targetCurrency;

      if (!title.trim() || isRescan) {
        const nextTitle = (ext.merchant || ext.description || '').trim();
        if (nextTitle || !title.trim()) {
          title = nextTitle || 'Receipt';
        }
      }
      if (ext.expense_date && /^\d{4}-\d{2}-\d{2}$/.test(ext.expense_date)) {
        expenseDate = ext.expense_date;
      }

      extractedSubtotalMinor = ext.extracted_subtotal_minor ?? null;
      extractedTotalMinor = ext.extracted_total_minor ?? null;

      const formatAndNormalize = (minor: number): string =>
        normalizeAmountInputForCurrency(
          minorToInputString(minor, scanFormatCurrency),
          targetCurrency,
        );

      taxInput = ext.tax_minor > 0 ? formatAndNormalize(ext.tax_minor) : '';
      tipInput = ext.tip_minor > 0 ? formatAndNormalize(ext.tip_minor) : '';
      feeInput = ext.fee_minor > 0 ? formatAndNormalize(ext.fee_minor) : '';
      discountInput = ext.discount_minor > 0 ? formatAndNormalize(ext.discount_minor) : '';

      if (ext.items && ext.items.length > 0) {
        items = ext.items.map((it) => {
          const discreteQty =
            typeof it.quantity === 'number' &&
            Number.isFinite(it.quantity) &&
            it.quantity >= 1
              ? Math.min(MAX_ITEM_QUANTITY, Math.max(1, Math.round(it.quantity)))
              : Math.min(
                  MAX_ITEM_QUANTITY,
                  Math.max(1, Math.round((it.quantity_milli ?? 1000) / 1000)),
                );
          return makeItem(
            it.description,
            String(discreteQty),
            formatAndNormalize(it.amount_minor),
          );
        });
      } else {
        items = [makeItem()];
      }
    }

    pendingAttempt = null;
    rescanningView = false;
    scanComplete = true;
  }

  async function extractStagedReceipt(targetReceiptId: string): Promise<void> {
    if (!targetReceiptId) return;
    stopCapture();
    abortPendingScan();
    const seq = ++scanSeq;
    const controller = new AbortController();
    scanAbortController = controller;

    cameraError = null;
    scanError = null;
    scanUnavailable = false;
    submitError = null;
    scanning = true;

    try {
      rememberScanPhotoSent();
      const scanRes = await api.receipts.extract(targetReceiptId, {
        group_id: selectedGroup?.id,
        currency,
        signal: controller.signal,
      });

      if (seq !== scanSeq || !open) return;

      applyScanResponse(scanRes, false);
    } catch (err) {
      if (
        seq !== scanSeq ||
        !open ||
        (err instanceof DOMException && err.name === 'AbortError')
      ) {
        return;
      }
      if (err instanceof APIError && err.code === 'RECEIPT_SCAN_UNAVAILABLE') {
        scanUnavailable = true;
        scanError =
          'AI receipt scanning is not configured on this server. You can enter the line items manually while referencing your photo.';
      } else {
        scanError = extractErrorMessage(
          err,
          'Could not read receipt image. Retry or enter items manually.',
        );
      }
    } finally {
      if (seq === scanSeq) {
        scanning = false;
        scanAbortController = null;
      }
    }
  }

  async function processImageFile(
    rawFile: File,
    opts?: { skipCompression?: boolean },
  ): Promise<void> {
    if (!rawFile) return;
    stopCapture();
    abortPendingScan();
    const seq = ++scanSeq;
    const controller = new AbortController();
    scanAbortController = controller;

    const skipCompression = Boolean(opts?.skipCompression);
    pendingAttempt = { file: rawFile, skipCompression };

    cameraError = null;
    scanError = null;
    scanUnavailable = false;
    submitError = null;
    scanning = true;

    const isRescan = scanComplete && Boolean(previewUrl);
    const preserveCommittedPreview = isRescan || Boolean(receiptId && previewUrl);
    const nextPreviewUrl = URL.createObjectURL(rawFile);
    if (!preserveCommittedPreview) {
      revokePreview();
      previewUrl = nextPreviewUrl;
      ownsPreviewUrl = true;
    }

    try {
      const prepared = skipCompression ? rawFile : await compressReceiptImage(rawFile);
      if (seq !== scanSeq || !open) {
        if (preserveCommittedPreview) URL.revokeObjectURL(nextPreviewUrl);
        return;
      }

      // Every upload starts on the scan step, where the AI note is shown.
      rememberScanPhotoSent();
      const scanRes = await api.receipts.scan(prepared, {
        group_id: selectedGroup?.id,
        currency,
        signal: controller.signal,
      });

      if (seq !== scanSeq || !open) {
        if (preserveCommittedPreview) URL.revokeObjectURL(nextPreviewUrl);
        return;
      }

      if (preserveCommittedPreview) {
        revokePreview();
        previewUrl = nextPreviewUrl;
        ownsPreviewUrl = true;
      }

      applyScanResponse(scanRes, isRescan);
    } catch (err) {
      if (preserveCommittedPreview) {
        URL.revokeObjectURL(nextPreviewUrl);
      }
      if (
        seq !== scanSeq ||
        !open ||
        (err instanceof DOMException && err.name === 'AbortError')
      ) {
        return;
      }
      if (err instanceof APIError && err.code === 'RECEIPT_SCAN_UNAVAILABLE') {
        scanUnavailable = true;
        scanError =
          'AI receipt scanning is not configured on this server. You can enter the line items manually while referencing your photo.';
      } else {
        scanError = extractErrorMessage(
          err,
          'Could not scan receipt image. Try another photo or enter items manually.',
        );
      }
    } finally {
      if (seq === scanSeq) {
        scanning = false;
        scanAbortController = null;
      }
    }
  }

  function handleFileSelected(e: Event): void {
    const input = e.currentTarget as HTMLInputElement;
    const file = input.files?.[0];
    input.value = '';
    if (file) {
      void processImageFile(file);
    }
  }

  function handleDrop(e: DragEvent): void {
    e.preventDefault();
    dragActive = false;
    const files = e.dataTransfer?.files;
    const file = files?.[0];
    if (files && files.length > 1) {
      toast.info('Only one receipt photo per expense — using the first photo');
    }
    if (file) {
      void processImageFile(file);
    }
  }

  function addItemRow(): void {
    items = [...items, makeItem()];
  }

  function removeItemRow(key: string): void {
    if (items.length <= 1) {
      items = [makeItem()];
      return;
    }
    items = items.filter((r) => r.key !== key);
  }

  function mergeUniqueFriendNames(existing: string[], incoming: string[]): string[] {
    const seen = new Set(existing.map((n) => n.toLowerCase()));
    const next = [...existing];
    for (const raw of incoming) {
      const trimmed = raw.trim().slice(0, 60);
      if (!trimmed) continue;
      const lower = trimmed.toLowerCase();
      if (seen.has(lower)) continue;
      seen.add(lower);
      next.push(trimmed);
    }
    return next;
  }

  function commitFriendDraftAsChips(): void {
    if (!friendDraftInput.trim()) {
      friendDraftInput = '';
      return;
    }
    pendingFriends = mergeUniqueFriendNames(
      pendingFriends,
      friendDraftInput.split(/[,\r\n]+/),
    );
    friendDraftInput = '';
  }

  function handleFriendInput(e: Event & { currentTarget: HTMLInputElement }): void {
    const val = e.currentTarget.value;
    if (submitting) return;
    if (/[,\r\n]/.test(val)) {
      const parts = val.split(/[,\r\n]/);
      const trailing = parts.pop() ?? '';
      pendingFriends = mergeUniqueFriendNames(pendingFriends, parts);
      friendDraftInput = trailing.trimStart();
    }
  }

  function handleFriendPaste(e: ClipboardEvent): void {
    if (submitting) {
      e.preventDefault();
      return;
    }
    const pasted = e.clipboardData?.getData('text') ?? '';
    if (!/[,\r\n]/.test(pasted)) return;

    e.preventDefault();
    const input = friendInputEl;
    const start = input?.selectionStart ?? friendDraftInput.length;
    const end = input?.selectionEnd ?? friendDraftInput.length;
    const combined =
      friendDraftInput.slice(0, start) + pasted + friendDraftInput.slice(end);
    pendingFriends = mergeUniqueFriendNames(pendingFriends, combined.split(/[,\r\n]+/));
    friendDraftInput = '';
    focusInView(friendInputEl);
  }

  function handleFriendKeydown(e: KeyboardEvent): void {
    if (e.isComposing) return;
    if (submitting) {
      if (e.key === 'Enter') e.preventDefault();
      return;
    }

    if (e.key === ',') {
      e.preventDefault();
      commitFriendDraftAsChips();
      return;
    }

    if (e.key === 'Enter') {
      if (friendDraftInput.trim() !== '' || e.shiftKey) {
        e.preventDefault();
        commitFriendDraftAsChips();
      }
      return;
    }

    if (e.key === 'Backspace' && friendDraftInput === '' && pendingFriends.length > 0) {
      e.preventDefault();
      pendingFriends = pendingFriends.slice(0, -1);
    }
  }

  function removePendingFriend(index: number): void {
    if (submitting) return;
    pendingFriends = pendingFriends.filter((_, i) => i !== index);
    focusInView(friendInputEl);
  }

  async function handleSubmit(): Promise<void> {
    if (!canSubmit) return;
    submitting = true;
    submitError = null;
    const idemKey = draftIdempotencyKey || (draftIdempotencyKey = generateIdempotencyKey());

    try {
      let result: CreateReceiptFirstResponse;

      if (destinationGroupId === NEW_GROUP_VALUE) {
        const payload: CreateReceiptFirstExpenseInput = {
          group_name: newGroupName.trim(),
          title: title.trim(),
          expense_date: expenseDate || undefined,
          currency,
          tax_minor: parsedTaxMinor,
          tip_minor: parsedTipMinor,
          fee_minor: parsedFeeMinor,
          discount_minor: parsedDiscountMinor,
          items: parsedItems.valid,
          receipt_id: receiptId,
        };
        const friends = mergeUniqueFriendNames(
          pendingFriends,
          friendDraftInput.split(/[,\r\n]+/),
        );
        if (friends.length > 0) {
          payload.initial_members = friends;
        }
        result = await api.receipts.createExpense(payload, idemKey);
      } else {
        const targetGroup = selectedGroup;
        if (!targetGroup) {
          throw new Error('Selected group is no longer available');
        }
        const payload: CreateItemizedExpenseInput = {
          title: title.trim(),
          expense_date: expenseDate || undefined,
          paid_currency: currency,
          settle_currency: currency,
          paid_by_member_id: paidByMemberId,
          tax_minor: parsedTaxMinor,
          tip_minor: parsedTipMinor,
          fee_minor: parsedFeeMinor,
          discount_minor: parsedDiscountMinor,
          items: parsedItems.valid,
          receipt_id: receiptId,
        };
        const detail = await api.itemized.create(targetGroup.id, payload, idemKey);
        result = {
          group: targetGroup,
          created_group: false,
          detail,
        };
      }

      toast.success(`Saved "${result.detail.expense.title}"`);
      onClose();
      try {
        await onCreated(result);
      } catch (refreshErr) {
        toast.error(extractErrorMessage(refreshErr, 'Saved expense, but failed to refresh group'));
      }
    } catch (err) {
      submitError = extractErrorMessage(err, 'Could not save itemized expense');
    } finally {
      submitting = false;
    }
  }
</script>

<input
  bind:this={cameraInputEl}
  type="file"
  accept="image/*"
  capture="environment"
  class="sr-only"
  tabindex="-1"
  aria-hidden="true"
  onchange={handleFileSelected}
/>

<Modal
  {open}
  {onClose}
  {onBack}
  backLabel="Back to split"
  mobile="sheet"
  {dirty}
  busy={submitting}
  hideCloseButton={submitting}
  size="lg"
  title="Add items"
>
  <div class="srm-root" data-modal-busy={submitting ? 'true' : undefined}>
    <!-- Top Mode Switcher (phones use the large buttons on the scan step instead) -->
    {#if !(phoneLayout.current && showScanStep)}
      <div class="srm-tabs" role="tablist" aria-label="Entry mode">
        <button
          type="button"
          role="tab"
          aria-selected={tab === 'scan'}
          class="srm-tab {tab === 'scan' ? 'active' : ''}"
          disabled={scanning}
          onclick={() => {
            tab = 'scan';
          }}
        >
          <Icon name="camera" size={13} />
          <span>Scan photo</span>
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === 'manual'}
          class="srm-tab {tab === 'manual' ? 'active' : ''}"
          disabled={scanning}
          onclick={() => {
            stopCapture();
            rescanningView = false;
            cameraError = null;
            tab = 'manual';
          }}
        >
          <Icon name="receipt" size={13} />
          <span>Enter manually</span>
        </button>
      </div>
    {/if}

    <!-- Hidden File Input -->
    <input
      bind:this={fileInputEl}
      type="file"
      accept="image/*"
      class="sr-only"
      onchange={handleFileSelected}
    />

    <!-- STEP 1: Scan Dropzone (initial scan or returning via Rescan) -->
    {#if showScanStep}
      {#if rescanningView && scanComplete && !scanning}
        <div class="srm-rescan-back-bar">
          <button
            type="button"
            class="srm-back-to-review"
            onclick={() => {
              stopCapture();
              scanError = null;
              cameraError = null;
              rescanningView = false;
            }}
          >
            <Icon name="chevron-left" size={14} />
            <span>Back to review</span>
          </button>
        </div>
      {/if}

      {#if !scanning && captureMode === 'phone'}
        <PhoneHandoffPanel
          onPhoto={(file) => void processImageFile(file, { skipCompression: true })}
          onBack={() => {
            cameraError = null;
            captureMode = 'none';
          }}
          onUseComputerCamera={() => void startDesktopWebcam()}
          {cameraError}
          {cameraStarting}
        />
      {:else if !scanning && captureMode === 'webcam' && webcamStream}
        <WebcamCapture
          stream={webcamStream}
          onPhoto={(file) => void processImageFile(file)}
          onBack={stopCapture}
          onError={(msg) => {
            cameraError = msg;
            stopCapture();
          }}
        />
      {:else}
        <div
          class="srm-dropzone {phoneLayout.current ? 'phone' : ''} {dragActive ? 'drag-active' : ''} {scanning ? 'busy' : ''}"
          role="region"
          aria-label="Upload receipt photo"
          ondragover={(e) => {
            e.preventDefault();
            dragActive = true;
          }}
          ondragleave={() => (dragActive = false)}
          ondrop={handleDrop}
        >
          {#if scanning}
            <div class="srm-scanning">
              {#if previewUrl}
                <img src={previewUrl} alt="Receipt being read" class="srm-scanning-thumb" />
              {:else}
                <span class="srm-spin-badge">
                  <Icon name="sparkles" size={18} />
                </span>
              {/if}
              <p class="srm-scan-title">Reading receipt…</p>
              <p class="srm-privacy-note">
                Sending photo to AI to extract line items.
                <a href="/privacy#receipt-scanning" target="_blank" rel="noopener noreferrer">Learn more</a>
              </p>
              <button
                type="button"
                class="btn btn-sm btn-ghost srm-skip-scan-btn"
                onclick={() => {
                  abortPendingScan();
                  scanning = false;
                  rescanningView = false;
                  tab = 'manual';
                  previewExpanded = Boolean(previewUrl);
                }}
              >
                Enter manually instead
              </button>
            </div>
          {:else}
            {#if phoneLayout.current}
              <div class="srm-phone-actions">
                <div class="srm-take-photo">
                  <GlassButton disabled={cameraStarting} onclick={handleTakePhotoClick}>
                    <Icon name="camera" size={18} />
                    <span>{cameraStarting ? 'Opening camera…' : 'Take photo'}</span>
                  </GlassButton>
                </div>
                <button
                  type="button"
                  class="btn srm-phone-btn"
                  onclick={() => {
                    cameraError = null;
                    fileInputEl?.click();
                  }}
                >
                  <Icon name="image" size={18} />
                  <span>Choose from library</span>
                </button>
                {#if !rescanningView}
                  <button
                    type="button"
                    class="btn btn-ghost srm-phone-btn"
                    onclick={() => {
                      cameraError = null;
                      tab = 'manual';
                    }}
                  >
                    <Icon name="receipt" size={18} />
                    <span>Enter by hand</span>
                  </button>
                {/if}
              </div>
            {:else}
              <span class="srm-upload-icon">
                <Icon name="upload" size={19} />
              </span>
              <p class="srm-drop-title">Drop a receipt</p>
              <p class="srm-drop-sub">JPEG, PNG, WebP</p>
              <div class="srm-upload-actions">
                <button
                  type="button"
                  class="btn btn-primary"
                  onclick={() => {
                    cameraError = null;
                    fileInputEl?.click();
                  }}
                >
                  <Icon name="image" size={13} />
                  <span>Choose photo</span>
                </button>
                <button
                  type="button"
                  class="btn srm-camera-btn"
                  onclick={handleTakePhotoClick}
                >
                  <Icon name="smartphone" size={13} />
                  <span>Take photo</span>
                </button>
              </div>
            {/if}
            {#if cameraError}
              <p class="srm-camera-error" role="alert">
                <Icon name="alert-circle" size={13} />
                <span>{cameraError}</span>
              </p>
            {/if}
            <p class="srm-privacy-note">
              Photos are sent to an AI provider to read items. Cover card numbers and private details.
              <a href="/privacy#receipt-scanning" target="_blank" rel="noopener noreferrer">Learn more</a>
            </p>
          {/if}
        </div>
      {/if}

      {#if scanError}
        <div class="srm-alert {scanUnavailable ? 'warn' : 'error'}" role="alert">
          <div class="srm-alert-head">
            <Icon name="alert-triangle" size={14} />
            <span>{scanUnavailable ? 'Scanner not configured' : 'Scan failed'}</span>
          </div>
          <p class="srm-alert-msg">{scanError}</p>
          <div class="srm-alert-actions">
            {#if !scanUnavailable && (pendingAttempt || receiptId)}
              <button
                type="button"
                class="btn btn-sm btn-primary"
                disabled={scanning}
                onclick={() => {
                  if (pendingAttempt) {
                    void processImageFile(pendingAttempt.file, {
                      skipCompression: pendingAttempt.skipCompression,
                    });
                  } else if (receiptId) {
                    void extractStagedReceipt(receiptId);
                  }
                }}
              >
                Retry scan
              </button>
            {/if}
            {#if rescanningView && scanComplete}
              <button
                type="button"
                class="btn btn-sm"
                onclick={() => {
                  scanError = null;
                  rescanningView = false;
                }}
              >
                Back to review
              </button>
            {:else}
              <button
                type="button"
                class="btn btn-sm {scanUnavailable || (!pendingAttempt && !receiptId) ? 'btn-primary' : ''}"
                onclick={() => {
                  rescanningView = false;
                  tab = 'manual';
                  previewExpanded = Boolean(previewUrl);
                }}
              >
                Enter manually
              </button>
            {/if}
            {#if !scanUnavailable}
              <button
                type="button"
                class="btn btn-sm"
                onclick={() => fileInputEl?.click()}
              >
                Try another photo
              </button>
            {/if}
          </div>
        </div>
      {/if}
    {/if}

    <!-- STEP 2: Review & Edit Form -->
    {#if showReviewForm}
      <!-- Rescan Failure Banner (visible in review/edit view too) -->
      {#if scanError}
        <div class="srm-alert {scanUnavailable ? 'warn' : 'error'}" role="alert">
          <div class="srm-alert-head">
            <Icon name="alert-triangle" size={14} />
            <span>{scanUnavailable ? 'Scanner not configured' : 'Rescan failed'}</span>
          </div>
          <p class="srm-alert-msg">{scanError}</p>
          <div class="srm-alert-actions">
            {#if !scanUnavailable}
              <button
                type="button"
                class="btn btn-sm"
                disabled={scanning}
                onclick={() => fileInputEl?.click()}
              >
                Try another photo
              </button>
            {/if}
            <button
              type="button"
              class="btn btn-sm btn-ghost"
              onclick={() => (scanError = null)}
            >
              Dismiss
            </button>
          </div>
        </div>
      {/if}

      <!-- Subtle Non-Blocking Currency Info Note (when explicit receipt currency differs from active currency) -->
      {#if showDetectedCurrencyNote && detectedCurrency}
        <div class="srm-alert info" role="status">
          <div class="srm-alert-head">
            <Icon name="info" size={14} />
            <span>
              Receipt looks like {detectedCurrency} — using {currency}.{#if detectedCurrencyDecimalsDiffer}{' '}Double-check amounts for {currency}.{/if}
            </span>
          </div>
          {#if allowedCurrencyCodes.includes(detectedCurrency) || compatibleGroupsForDetected.length > 0 || selectedGroup !== null}
            <div class="srm-alert-actions">
              {#if allowedCurrencyCodes.includes(detectedCurrency)}
                <button
                  type="button"
                  class="btn btn-sm"
                  onclick={() => handleCurrencyChange(detectedCurrency!)}
                >
                  Switch to {detectedCurrency}
                </button>
              {:else}
                {#if compatibleGroupsForDetected.length > 0}
                  <button
                    type="button"
                    class="btn btn-sm"
                    onclick={() => {
                      const target = compatibleGroupsForDetected[0];
                      destinationGroupId = target.id;
                      handleCurrencyChange(detectedCurrency!);
                    }}
                  >
                    Use "{compatibleGroupsForDetected[0].name}"
                  </button>
                {/if}
                {#if selectedGroup !== null}
                  <button
                    type="button"
                    class="btn btn-sm"
                    onclick={() => {
                      destinationGroupId = NEW_GROUP_VALUE;
                      handleCurrencyChange(detectedCurrency!);
                    }}
                  >
                    New {detectedCurrency} group
                  </button>
                {/if}
              {/if}
            </div>
          {/if}
        </div>
      {/if}

      <!-- Discrepancy Banner (never hide or silently adjust numbers) -->
      {#if visibleDiscrepancies.length > 0}
        <div class="srm-alert warn" role="alert">
          <div class="srm-alert-head">
            <Icon name="alert-triangle" size={14} />
            <span>
              {hasMathDiscrepancy ? 'Check receipt math' : 'Review receipt details'} ({visibleDiscrepancies.length} {visibleDiscrepancies.length === 1 ? 'note' : 'notes'})
            </span>
          </div>
          <ul class="srm-disc-list">
            {#each visibleDiscrepancies as disc, i (`${disc.code}-${i}`)}
              <li class="srm-disc-item {disc.severity === 'error' ? 'severe' : ''}">
                {disc.message}
              </li>
            {/each}
          </ul>
          {#if extractedSubtotalMinor !== null || extractedTotalMinor !== null}
            <div class="srm-disc-meta mono-num">
              {#if extractedSubtotalMinor !== null}
                <span>
                  {discrepancyFooterDiffers
                    ? `Printed subtotal (${discrepancyFooterCurrency})`
                    : 'Receipt subtotal'}:
                  {formatMinor(extractedSubtotalMinor, discrepancyFooterCurrency)}
                </span>
              {/if}
              {#if extractedTotalMinor !== null}
                <span>
                  {discrepancyFooterDiffers
                    ? `Printed total (${discrepancyFooterCurrency})`
                    : 'Receipt total'}:
                  {formatMinor(extractedTotalMinor, discrepancyFooterCurrency)}
                </span>
              {/if}
            </div>
          {/if}
        </div>
      {/if}

      <!-- Collapsible Receipt Photo Preview -->
      {#if previewUrl}
        <div class="srm-preview-bar">
          <div class="srm-preview-head">
            <button
              type="button"
              class="srm-preview-toggle"
              onclick={() => (previewExpanded = !previewExpanded)}
            >
              <Icon name="image" size={13} />
              <span>Receipt photo</span>
              {#if scanProvider}
                <span class="srm-provider-pill">{scanProvider}</span>
              {/if}
              <Icon name={previewExpanded ? 'chevron-up' : 'chevron-down'} size={13} />
            </button>

            <div class="srm-preview-tools">
              <button
                type="button"
                class="btn btn-sm btn-ghost"
                onclick={() => (lightboxOpen = true)}
              >
                Zoom
              </button>
              <button
                type="button"
                class="btn btn-sm btn-ghost"
                disabled={scanning || submitting}
                onclick={() => {
                  scanError = null;
                  cameraError = null;
                  stopCapture();
                  tab = 'scan';
                  rescanningView = true;
                }}
              >
                {scanning ? 'Rescanning…' : 'Rescan'}
              </button>
            </div>
          </div>

          {#if previewExpanded}
            <button
              type="button"
              class="srm-preview-img-wrap"
              onclick={() => (lightboxOpen = true)}
              aria-label="Inspect full receipt photo"
            >
              <img src={previewUrl} alt="Uploaded receipt preview" class="srm-preview-img" />
            </button>
          {/if}
        </div>
      {/if}

      <!-- Destination Group (Group-First or Receipt-First) -->
      <div class="srm-section">
        <div class={showGroupPicker ? 'srm-grid-2' : 'srm-grid-1'}>
          {#if showGroupPicker}
            <div class="srm-field">
              <span class="srm-label">Group</span>
              <PopoverSelect
                options={groupOptions}
                value={destinationGroupId}
                onSelect={(val) => {
                  destinationGroupId = val;
                }}
                ariaLabel="Destination group"
                minWidth={220}
              />
            </div>
          {/if}

          <div class="srm-field">
            <span class="srm-label">Currency</span>
            <PopoverSelect
              options={currencyOptions}
              value={currency}
              onSelect={handleCurrencyChange}
              ariaLabel="Receipt currency"
              minWidth={150}
              class="srm-currency"
            />
          </div>
        </div>

        {#if destinationGroupId === NEW_GROUP_VALUE}
          <div class="srm-new-group-box">
            <div class="srm-field">
              <label class="srm-label" for="srm-group-name">New group name</label>
              <input
                id="srm-group-name"
                type="text"
                class="input"
                bind:value={newGroupName}
                oninput={() => (newGroupNameTouched = true)}
                placeholder="e.g. Sushi Night — Dec 29"
                autocomplete="off"
              />
            </div>

            <div class="srm-field">
              <label class="srm-label" for="srm-friends">Friends (optional)</label>
              <!-- svelte-ignore a11y_click_events_have_key_events -->
              <!-- svelte-ignore a11y_no_static_element_interactions -->
              <div
                class="srm-chip-box {submitting ? 'busy' : ''}"
                onclick={(e) => {
                  if (!(e.target as HTMLElement | null)?.closest('button')) {
                    focusInView(friendInputEl);
                  }
                }}
              >
                <div class="srm-chip-flow">
                  {#each pendingFriends as name, idx (name)}
                    <span class="srm-name-chip">
                      <span>{name}</span>
                      <button
                        type="button"
                        class="srm-name-chip-remove"
                        aria-label="Remove {name}"
                        disabled={submitting}
                        onmousedown={(e) => e.preventDefault()}
                        onclick={(e) => {
                          e.stopPropagation();
                          removePendingFriend(idx);
                        }}
                      >
                        <Icon name="x" size={11} />
                      </button>
                    </span>
                  {/each}
                  <input
                    bind:this={friendInputEl}
                    id="srm-friends"
                    class="srm-chip-inline-input"
                    type="text"
                    bind:value={friendDraftInput}
                    placeholder={pendingFriends.length === 0
                      ? 'Names, e.g. Jay, Joe, Julian'
                      : 'Add another...'}
                    maxlength={120}
                    autocomplete="off"
                    readonly={submitting}
                    oninput={handleFriendInput}
                    onpaste={handleFriendPaste}
                    onkeydown={handleFriendKeydown}
                    onblur={commitFriendDraftAsChips}
                  />
                </div>
              </div>
              <p class="srm-chip-help">
                Separate with commas, or leave blank and share a claim link.
              </p>
            </div>
          </div>
        {:else}
          <div class="srm-field">
            <span class="srm-label">Paid by</span>
            <PopoverSelect
              options={memberOptions}
              value={paidByMemberId}
              onSelect={(val) => {
                paidByMemberId = val;
              }}
              disabled={loadingMembers || memberOptions.length === 0}
              placeholder={loadingMembers ? 'Loading members…' : 'Paid by'}
              ariaLabel="Paid by member"
              minWidth={180}
            />
          </div>
        {/if}
      </div>

      <!-- Expense Title & Date -->
      <div class="srm-grid-title">
        <div class="srm-field flex-1">
          <label class="srm-label" for="srm-title">Expense title</label>
          <input
            id="srm-title"
            type="text"
            class="input"
            bind:value={title}
            placeholder="e.g. Izakaya Dinner"
            autocomplete="off"
          />
        </div>

        <div class="srm-field srm-date-col">
          <label class="srm-label" for="srm-date">Date</label>
          <input
            id="srm-date"
            type="date"
            class="input srm-date-input"
            bind:value={expenseDate}
          />
        </div>
      </div>

      <!-- Line Items Table -->
      <div class="srm-items-section">
        <div class="srm-items-head">
          <span class="srm-label">Line items</span>
          <span class="srm-items-count mono-num">
            {parsedItems.valid.length} {parsedItems.valid.length === 1 ? 'item' : 'items'}
          </span>
        </div>

        <div class="srm-items-list">
          {#each items as row, idx (row.key)}
            <div class="srm-item-entry">
              <div class="srm-item-row">
                <input
                  type="text"
                  class="input srm-item-desc"
                  bind:value={row.description}
                  placeholder="Item description"
                  aria-label="Item {idx + 1} description"
                  autocomplete="off"
                />
                <input
                  type="text"
                  inputmode="numeric"
                  class="input mono-num srm-item-qty {parsedItems.rowErrors[idx]?.qtyError ? 'invalid' : ''}"
                  bind:value={row.qty}
                  placeholder="1"
                  title="Quantity (whole number, e.g. 1, 2, 4)"
                  aria-label="Item {idx + 1} quantity"
                  aria-invalid={parsedItems.rowErrors[idx]?.qtyError ? 'true' : undefined}
                  aria-describedby={parsedItems.rowErrors[idx]?.qtyError
                    ? `srm-item-err-${row.key}`
                    : undefined}
                />
                <div class="srm-money-cell {parsedItems.rowErrors[idx]?.amountError ? 'invalid' : ''}">
                  <span class="srm-sym" aria-hidden="true">{currencySymbol}</span>
                  <input
                    type="text"
                    inputmode={amountInputMode}
                    class="srm-money-input mono-num"
                    bind:value={row.amount}
                    placeholder={amountPlaceholder(currency)}
                    aria-label="Item {idx + 1} total price"
                    aria-invalid={parsedItems.rowErrors[idx]?.amountError ? 'true' : undefined}
                    aria-describedby={parsedItems.rowErrors[idx]?.amountError
                      ? `srm-item-err-${row.key}`
                      : undefined}
                  />
                </div>
                <button
                  type="button"
                  class="btn-icon srm-del-row"
                  title="Remove row"
                  aria-label="Remove line item {idx + 1}"
                  onclick={() => removeItemRow(row.key)}
                >
                  <Icon name="x" size={13} />
                </button>
              </div>
              {#if parsedItems.rowErrors[idx]?.message}
                <p id="srm-item-err-{row.key}" class="srm-field-error srm-row-error">
                  {parsedItems.rowErrors[idx].message}
                </p>
              {/if}
            </div>
          {/each}
        </div>

        <button type="button" class="srm-add-row-btn" onclick={addItemRow}>
          <Icon name="plus" size={12} />
          <span>Add line item</span>
        </button>
      </div>

      <!-- Tax, Tip, Fee & Discount -->
      <div class="srm-extras-grid">
        <div class="srm-field">
          <label class="srm-label" for="srm-tax">Tax</label>
          <div class="srm-money-cell {taxError ? 'invalid' : ''}">
            <span class="srm-sym" aria-hidden="true">{currencySymbol}</span>
            <input
              id="srm-tax"
              type="text"
              inputmode={amountInputMode}
              class="srm-money-input mono-num"
              bind:value={taxInput}
              placeholder={amountPlaceholder(currency)}
              aria-invalid={taxError ? 'true' : undefined}
              aria-describedby={taxError ? 'srm-tax-err' : undefined}
            />
          </div>
          {#if taxError}
            <span id="srm-tax-err" class="srm-field-error">{taxError}</span>
          {/if}
        </div>

        <div class="srm-field">
          <label class="srm-label" for="srm-tip">Tip</label>
          <div class="srm-money-cell {tipError ? 'invalid' : ''}">
            <span class="srm-sym" aria-hidden="true">{currencySymbol}</span>
            <input
              id="srm-tip"
              type="text"
              inputmode={amountInputMode}
              class="srm-money-input mono-num"
              bind:value={tipInput}
              placeholder={amountPlaceholder(currency)}
              aria-invalid={tipError ? 'true' : undefined}
              aria-describedby={tipError ? 'srm-tip-err' : undefined}
            />
          </div>
          {#if tipError}
            <span id="srm-tip-err" class="srm-field-error">{tipError}</span>
          {/if}
        </div>

        <div class="srm-field">
          <label class="srm-label" for="srm-fee">Fees</label>
          <div class="srm-money-cell {feeError ? 'invalid' : ''}">
            <span class="srm-sym" aria-hidden="true">{currencySymbol}</span>
            <input
              id="srm-fee"
              type="text"
              inputmode={amountInputMode}
              class="srm-money-input mono-num"
              bind:value={feeInput}
              placeholder={amountPlaceholder(currency)}
              aria-invalid={feeError ? 'true' : undefined}
              aria-describedby={feeError ? 'srm-fee-err' : undefined}
            />
          </div>
          {#if feeError}
            <span id="srm-fee-err" class="srm-field-error">{feeError}</span>
          {/if}
        </div>

        <div class="srm-field">
          <label class="srm-label" for="srm-discount">Discount</label>
          <div class="srm-money-cell {discountError ? 'invalid' : ''}">
            <span class="srm-sym" aria-hidden="true">-{currencySymbol}</span>
            <input
              id="srm-discount"
              type="text"
              inputmode={amountInputMode}
              class="srm-money-input mono-num"
              bind:value={discountInput}
              placeholder={amountPlaceholder(currency)}
              aria-invalid={discountError ? 'true' : undefined}
              aria-describedby={discountError ? 'srm-discount-err' : undefined}
            />
          </div>
          {#if discountError}
            <span id="srm-discount-err" class="srm-field-error">{discountError}</span>
          {/if}
        </div>
      </div>

      <!-- Live Computed Total Bar -->
      <div class="srm-summary-bar">
        <div class="srm-total-row">
          <span class="srm-total-formula mono-num">
            Subtotal {formatMinor(parsedItems.subtotal, currency)}
            {#if parsedTaxMinor > 0} + Tax {formatMinor(parsedTaxMinor, currency)}{/if}
            {#if parsedTipMinor > 0} + Tip {formatMinor(parsedTipMinor, currency)}{/if}
            {#if parsedFeeMinor > 0} + Fee {formatMinor(parsedFeeMinor, currency)}{/if}
            {#if parsedDiscountMinor > 0} - Disc {formatMinor(parsedDiscountMinor, currency)}{/if}
          </span>
          <span class="srm-total-amount mono-num">
            {formatMinor(Math.max(0, computedTotalMinor), currency)}
          </span>
        </div>
      </div>

      {#if saveDisabledReason}
        <p class="srm-disabled-reason" role="status">
          <Icon name="info" size={12} />
          <span>{saveDisabledReason}</span>
        </p>
      {/if}

      {#if submitError}
        <p class="srm-inline-error" role="alert">{submitError}</p>
      {/if}
    {/if}
  </div>

  {#snippet footer({ close })}
    <button
      type="button"
      class="btn srm-foot-btn"
      disabled={submitting}
      onclick={close}
    >
      Cancel
    </button>

    {#if showReviewForm}
      <button
        type="button"
        class="btn btn-primary srm-foot-btn"
        disabled={!canSubmit}
        onclick={() => void handleSubmit()}
      >
        {submitting ? 'Saving…' : 'Save expense'}
      </button>
    {/if}
  {/snippet}
</Modal>

<!-- Receipt Zoom Lightbox -->
<ReceiptLightbox
  open={lightboxOpen && Boolean(previewUrl)}
  src={previewUrl}
  alt="Full size receipt"
  title={title.trim() || 'Receipt photo'}
  onClose={() => (lightboxOpen = false)}
/>

<style>
  .srm-root {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }

  .srm-tabs {
    display: inline-flex;
    align-self: flex-start;
    padding: 3px;
    border-radius: var(--radius-md);
    background: var(--bg-subtle);
    border: 1px solid var(--border-hairline);
    gap: 3px;
  }

  .srm-tab {
    height: 28px;
    padding: 0 11px;
    border-radius: var(--radius-sm);
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-secondary);
    display: inline-flex;
    align-items: center;
    gap: 6px;
    transition: background var(--dur-fast) ease, color var(--dur-fast) ease, box-shadow var(--dur-fast) ease;
  }

  .srm-tab:hover:not(:disabled):not(.active) {
    color: var(--ink-primary);
  }

  .srm-tab.active {
    background: var(--bg-canvas);
    color: var(--ink-primary);
    box-shadow: var(--shadow-xs);
  }

  /* Dropzone */
  .srm-dropzone {
    border: 1.5px dashed var(--border-strong);
    border-radius: var(--radius-lg);
    background: var(--bg-sidebar);
    padding: 28px 18px;
    display: flex;
    flex-direction: column;
    align-items: center;
    justify-content: center;
    text-align: center;
    gap: 7px;
    transition: border-color var(--dur-fast) ease, background var(--dur-fast) ease;
  }

  .srm-dropzone.drag-active {
    border-color: var(--focus-ring);
    background: var(--bg-selected);
  }

  .srm-rescan-back-bar {
    display: flex;
    align-items: center;
  }

  .srm-back-to-review {
    display: inline-flex;
    align-items: center;
    gap: 4px;
    padding: 4px 2px;
    border: none;
    background: none;
    font-size: 12.5px;
    font-weight: 500;
    color: var(--ink-secondary);
    cursor: pointer;
    transition: color var(--dur-fast) var(--ease-out);
  }

  .srm-back-to-review:hover {
    color: var(--ink-primary);
  }

  @media (max-width: 767px) {
    .srm-back-to-review {
      min-height: 44px;
      font-size: 14px;
      padding: 6px 4px;
    }
  }

  .srm-camera-error {
    margin-top: 6px;
    display: inline-flex;
    align-items: center;
    gap: 5px;
    padding: 6px 10px;
    border-radius: var(--radius-sm);
    background: var(--warn-bg);
    border: 1px solid var(--warn-border);
    color: var(--warn-ink);
    font-size: 12px;
    line-height: 1.35;
    text-align: left;
  }

  .srm-upload-icon,
  .srm-spin-badge {
    width: 40px;
    height: 40px;
    border-radius: var(--radius-md);
    background: var(--bg-canvas);
    border: 1px solid var(--border-hairline);
    color: var(--ink-primary);
    display: inline-flex;
    align-items: center;
    justify-content: center;
    margin-bottom: 2px;
  }

  .srm-spin-badge {
    animation: srmPulse 1.2s ease-in-out infinite;
  }

  @keyframes srmPulse {
    0%,
    100% {
      opacity: 0.55;
      transform: scale(0.96);
    }
    50% {
      opacity: 1;
      transform: scale(1.03);
    }
  }

  .srm-drop-title,
  .srm-scan-title {
    font-size: 13.5px;
    font-weight: 600;
    color: var(--ink-primary);
  }

  .srm-drop-sub {
    font-size: 12px;
    color: var(--ink-secondary);
  }

  .srm-upload-actions {
    margin-top: 8px;
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
    justify-content: center;
  }

  .srm-scanning {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 8px;
    padding: 8px 0;
  }

  .srm-scanning-thumb {
    width: 64px;
    height: 80px;
    object-fit: cover;
    border-radius: var(--radius-md);
    border: 1px solid var(--border-strong);
    box-shadow: var(--shadow-xs);
    animation: srmPulse 1.4s ease-in-out infinite;
  }

  .srm-skip-scan-btn {
    margin-top: 2px;
  }

  /* Alert / Discrepancies */
  .srm-alert {
    padding: 10px 12px;
    border-radius: var(--radius-md);
    display: flex;
    flex-direction: column;
    gap: 6px;
    font-size: 12px;
  }

  .srm-alert.info {
    background: var(--bg-selected);
    border: 1px solid var(--border-selected);
    color: var(--ink-primary);
  }

  .srm-alert.warn {
    background: var(--warn-bg);
    border: 1px solid var(--warn-border);
    color: var(--ink-primary);
  }

  .srm-alert.error {
    background: var(--neg-bg);
    border: 1px solid var(--neg-border);
    color: var(--ink-primary);
  }

  .srm-alert-head {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    font-weight: 600;
    color: var(--warn-ink);
  }

  .srm-alert.info .srm-alert-head {
    color: var(--ink-primary);
    font-weight: 500;
  }

  .srm-alert.info .srm-alert-head :global(svg) {
    color: var(--focus-ring);
    flex-shrink: 0;
  }

  .srm-alert.error .srm-alert-head {
    color: var(--neg-ink);
  }

  .srm-alert-msg {
    color: var(--ink-secondary);
    line-height: 1.45;
  }

  .srm-alert-actions {
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;
    margin-top: 2px;
  }

  .srm-disc-list {
    padding-left: 16px;
    display: flex;
    flex-direction: column;
    gap: 3px;
    color: var(--ink-secondary);
  }

  .srm-disc-item.severe {
    color: var(--neg-ink);
    font-weight: 500;
  }

  .srm-disc-meta {
    display: flex;
    flex-wrap: wrap;
    gap: 12px;
    font-size: 11px;
    color: var(--ink-secondary);
    padding-top: 4px;
    border-top: 1px solid var(--warn-border);
  }

  /* Preview Bar */
  .srm-preview-bar {
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-md);
    background: var(--bg-sidebar);
    overflow: hidden;
  }

  .srm-preview-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 6px 8px;
    gap: 8px;
  }

  .srm-preview-toggle {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-secondary);
    padding: 2px 4px;
  }

  .srm-preview-toggle:hover {
    color: var(--ink-primary);
  }

  .srm-provider-pill {
    font-size: 10px;
    font-weight: 500;
    color: var(--ink-muted);
    background: var(--bg-canvas);
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-full);
    padding: 0 6px;
    text-transform: capitalize;
  }

  .srm-preview-tools {
    display: inline-flex;
    align-items: center;
    gap: 4px;
  }

  .srm-preview-img-wrap {
    width: 100%;
    max-height: 200px;
    overflow: hidden;
    border-top: 1px solid var(--border-subtle);
    display: flex;
    justify-content: center;
    background: var(--bg-canvas);
    padding: 8px;
  }

  .srm-preview-img {
    max-width: 100%;
    max-height: 184px;
    object-fit: contain;
    border-radius: var(--radius-xs);
  }

  /* Form Fields */
  .srm-section {
    display: flex;
    flex-direction: column;
    gap: 9px;
  }

  .srm-grid-2 {
    display: grid;
    grid-template-columns: minmax(0, 1.6fr) minmax(0, 1fr);
    gap: 10px;
  }

  .srm-grid-1 {
    display: grid;
  }

  /* The code says it already; the symbol stays in the menu, where it helps tell currencies apart */
  .srm-field :global(.srm-currency .ps-trigger-badge) {
    display: none;
  }

  .srm-grid-title {
    display: flex;
    gap: 10px;
    align-items: flex-end;
  }

  .srm-date-col {
    width: 146px;
    flex-shrink: 0;
  }

  .srm-date-input {
    font-size: 12px;
    padding: 0 8px;
  }

  .srm-new-group-box {
    padding: 10px;
    border-radius: var(--radius-md);
    border: 1px solid var(--border-hairline);
    background: var(--bg-sidebar);
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .srm-chip-box {
    display: flex;
    align-items: center;
    min-height: 36px;
    padding: 4px 8px;
    border-radius: var(--radius-md);
    background: var(--bg-canvas);
    border: 1px solid var(--border-hairline);
    cursor: text;
    transition:
      border-color var(--dur-fast) ease,
      box-shadow var(--dur-fast) ease;
  }

  .srm-chip-box:hover:not(.busy) {
    border-color: var(--border-strong);
  }

  .srm-chip-box:focus-within {
    border-color: var(--focus-ring);
    box-shadow: 0 0 0 3px var(--focus-ring-soft);
  }

  .srm-chip-box.busy {
    background: var(--bg-subtle);
  }

  .srm-chip-flow {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 5px;
  }

  .srm-name-chip {
    display: inline-flex;
    align-items: center;
    gap: 3px;
    height: 24px;
    max-width: 100%;
    padding: 0 4px 0 9px;
    border-radius: var(--radius-full);
    background: var(--bg-subtle);
    box-shadow:
      var(--shadow-xs),
      0 0 0 1px var(--border-hairline);
    font-size: 12px;
    font-weight: 500;
    color: var(--ink-primary);
    line-height: 1;
  }

  .srm-name-chip > span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }

  .srm-name-chip-remove {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    width: 16px;
    height: 16px;
    border-radius: 50%;
    color: var(--ink-muted);
    flex-shrink: 0;
    transition:
      background var(--dur-fast) ease,
      color var(--dur-fast) ease;
  }

  .srm-name-chip-remove:hover:not(:disabled) {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .srm-chip-inline-input {
    flex: 1 1 110px;
    min-width: 80px;
    height: 26px;
    border: none;
    outline: none;
    background: transparent;
    font-size: 13px;
    color: var(--ink-primary);
  }

  .srm-chip-inline-input::placeholder {
    color: var(--ink-muted);
  }

  .srm-chip-help {
    margin: 0;
    font-size: 11px;
    color: var(--ink-muted);
    line-height: 1.4;
  }

  .srm-field {
    display: flex;
    flex-direction: column;
    gap: 4px;
    min-width: 0;
  }

  .srm-field.flex-1 {
    flex: 1;
  }

  .srm-label {
    font-size: 11px;
    font-weight: 500;
    color: var(--ink-secondary);
  }

  /* Line Items Editor */
  .srm-items-section {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }

  .srm-items-head {
    display: flex;
    align-items: center;
    justify-content: space-between;
  }

  .srm-items-count {
    font-size: 11px;
    color: var(--ink-muted);
  }

  .srm-items-list {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }

  .srm-item-entry {
    display: flex;
    flex-direction: column;
    gap: 3px;
  }

  .srm-item-row {
    display: grid;
    grid-template-columns: minmax(0, 1fr) 58px 98px 28px;
    gap: 6px;
    align-items: center;
  }

  .srm-item-qty {
    text-align: center;
    padding: 0 5px;
    font-size: 12px;
  }

  .srm-item-qty.invalid {
    border-color: var(--neg-ink);
  }

  .srm-money-cell {
    display: flex;
    align-items: center;
    gap: 3px;
    height: 32px;
    padding: 0 7px;
    border: 1px solid var(--border-hairline);
    border-radius: var(--radius-sm);
    background: var(--bg-canvas);
    min-width: 0;
  }

  .srm-money-cell:focus-within {
    border-color: var(--focus-ring);
    box-shadow: 0 0 0 3px var(--focus-ring-soft);
  }

  .srm-money-cell.invalid {
    border-color: var(--neg-ink);
    background: var(--neg-bg);
  }

  .srm-money-cell.invalid:focus-within {
    border-color: var(--neg-ink);
    box-shadow: 0 0 0 3px rgba(225, 29, 72, 0.14);
  }

  .srm-field-error {
    margin: 0;
    font-size: 11px;
    line-height: 1.3;
    color: var(--neg-ink);
  }

  .srm-row-error {
    text-align: right;
    padding-right: 34px;
  }

  .srm-sym {
    font-size: 11px;
    color: var(--ink-muted);
    flex-shrink: 0;
  }

  .srm-money-input {
    width: 100%;
    min-width: 0;
    border: none;
    outline: none;
    background: transparent;
    text-align: right;
    font-size: 12.5px;
    color: var(--ink-primary);
  }

  .srm-del-row {
    color: var(--ink-muted);
  }

  .srm-del-row:hover {
    background: var(--neg-bg);
    color: var(--neg-ink);
  }

  .srm-add-row-btn {
    align-self: flex-start;
    height: 28px;
    padding: 0 9px;
    border-radius: var(--radius-sm);
    border: 1px dashed var(--border-strong);
    background: var(--bg-canvas);
    color: var(--ink-secondary);
    font-size: 12px;
    font-weight: 500;
    display: inline-flex;
    align-items: center;
    gap: 5px;
  }

  .srm-add-row-btn:hover {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  /* Extras */
  .srm-extras-grid {
    display: grid;
    grid-template-columns: repeat(4, minmax(0, 1fr));
    gap: 8px;
  }

  /* Summary Bar */
  .srm-summary-bar {
    padding: 10px 12px;
    border-radius: var(--radius-md);
    border: 1px solid var(--border-hairline);
    background: var(--bg-sidebar);
  }

  .srm-total-row {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 10px;
  }

  .srm-total-formula {
    font-size: 11px;
    color: var(--ink-muted);
    min-width: 0;
  }

  .srm-total-amount {
    font-size: 14px;
    font-weight: 600;
    color: var(--ink-primary);
    flex-shrink: 0;
  }

  .srm-disabled-reason {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    font-size: 11.5px;
    color: var(--ink-secondary);
    line-height: 1.35;
  }

  .srm-inline-error {
    font-size: 12px;
    color: var(--neg-ink);
    background: var(--neg-bg);
    border: 1px solid var(--neg-border);
    border-radius: var(--radius-sm);
    padding: 7px 10px;
  }

  .srm-dropzone.phone {
    border: none;
    background: transparent;
    padding: 0;
    gap: 12px;
  }

  .srm-phone-actions {
    align-self: stretch;
    display: flex;
    flex-direction: column;
    gap: 10px;
  }

  .srm-phone-btn {
    height: 56px;
    font-size: 16px;
    gap: 8px;
    border-radius: 13px;
  }

  .srm-take-photo {
    --glass-button-radius: 13px;
    width: 100%;
    height: 56px;
  }

  .srm-take-photo :global(button) {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 8px;
    width: 100%;
    height: 100%;
    font-size: 16px;
  }

  .srm-privacy-note {
    margin: 12px 0 0;
    max-width: 420px;
    font-size: 11.5px;
    line-height: 1.45;
    color: var(--ink-secondary);
    text-align: center;
  }

  .srm-privacy-note a {
    color: var(--ink-secondary);
    text-decoration: underline;
    text-underline-offset: 2px;
    text-decoration-color: var(--border-strong);
  }

  .srm-privacy-note a:hover {
    color: var(--ink-primary);
    text-decoration-color: var(--ink-primary);
  }

  @media (max-width: 600px) {
    .srm-grid-2 {
      grid-template-columns: 1fr;
    }

    .srm-grid-title {
      flex-direction: column;
      align-items: stretch;
    }

    .srm-date-col {
      width: 100%;
    }

    .srm-item-row {
      grid-template-columns: minmax(0, 1fr) 50px 84px 28px;
      gap: 5px;
    }

    .srm-extras-grid {
      grid-template-columns: repeat(2, minmax(0, 1fr));
    }

    .srm-total-row {
      flex-direction: column;
      gap: 3px;
    }

    .srm-tab {
      height: 36px;
      padding: 0 13px;
    }
  }

  /* Phones: 44px touch targets and 16px inputs (smaller text zooms iOS on focus). */
  @media (max-width: 767px) {
    .srm-tabs {
      align-self: stretch;
    }

    .srm-tab {
      flex: 1;
      justify-content: center;
      height: 44px;
      font-size: 14px;
    }

    .srm-root .btn,
    .srm-preview-toggle,
    .srm-add-row-btn,
    .srm-root :global(.ps-trigger),
    .btn.srm-foot-btn {
      min-height: 44px;
      min-width: 44px;
    }

    .srm-root .input {
      height: 44px;
    }

    /* 44px for the borderless input inside the cell, plus the cell's border. */
    .srm-money-cell {
      height: 46px;
    }

    .srm-root .input,
    .srm-money-input,
    .srm-chip-inline-input {
      font-size: 16px;
    }

    .srm-money-input {
      height: 100%;
    }

    .srm-item-entry {
      padding-bottom: 8px;
      border-bottom: 1px solid var(--border-hairline);
    }

    .srm-item-row {
      grid-template-columns: 72px minmax(0, 1fr) 44px;
      grid-template-areas:
        'desc desc del'
        'qty money money';
    }

    .srm-row-error {
      padding-right: 0;
    }

    .srm-item-desc {
      grid-area: desc;
    }

    .srm-item-qty {
      grid-area: qty;
    }

    .srm-item-row > .srm-money-cell {
      grid-area: money;
    }

    .srm-del-row {
      grid-area: del;
      width: 44px;
      height: 44px;
    }

    .srm-extras-grid {
      grid-template-columns: repeat(2, minmax(0, 1fr));
    }

    .srm-name-chip {
      height: 44px;
      padding-right: 0;
    }

    .srm-name-chip-remove {
      width: 44px;
      height: 44px;
    }

    .srm-chip-inline-input {
      height: 44px;
    }
  }
</style>
