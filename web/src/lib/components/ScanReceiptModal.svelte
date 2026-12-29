<script lang="ts">
  import Icon from './Icon.svelte';
  import Modal from './Modal.svelte';
  import PopoverSelect, { type PopoverSelectOption } from './PopoverSelect.svelte';
  import { api, APIError } from '../api/client';
  import {
    CURRENCY_LIST,
    formatMinor,
    getCurrencyInfo,
    minorToInputString,
    parseToMinor,
  } from '../currency';
  import { compressReceiptImage } from '../imageCompress';
  import {
    QUANTITY_SCALE,
    formatQuantityMilli,
    parseQuantityToMilli,
  } from '../itemized';
  import { extractErrorMessage, getGroupColor } from '../stores/app.svelte';
  import { toast } from '../stores/toast.svelte';
  import type {
    CreateItemPayload,
    CreateReceiptFirstPayload,
    CreateReceiptFirstResponse,
    ExtraChargeMode,
    Group,
    GroupMember,
    ReceiptDiscrepancy,
  } from '../types';

  export interface ScanReceiptOpenOptions {
    initialTab?: 'scan' | 'manual';
    title?: string;
    currency?: string;
    paidByMemberId?: string;
    fromQuickAdd?: boolean;
  }

  interface Props {
    open: boolean;
    initialTab?: 'scan' | 'manual';
    initialTitle?: string;
    initialCurrency?: string;
    initialPaidByMemberId?: string;
    groups: Group[];
    activeGroup: Group | null;
    activeMembers: GroupMember[];
    currentUserId: string | null;
    onClose: () => void;
    onCreated: (result: CreateReceiptFirstResponse) => void | Promise<void>;
  }

  interface DraftLineItem {
    key: string;
    description: string;
    qty: string;
    amount: string;
  }

  const NEW_GROUP_VALUE = '__new__';

  let {
    open,
    initialTab = 'scan',
    initialTitle = '',
    initialCurrency,
    initialPaidByMemberId,
    groups,
    activeGroup,
    activeMembers,
    currentUserId,
    onClose,
    onCreated,
  }: Props = $props();

  let tab = $state<'scan' | 'manual'>('scan');
  let scanComplete = $state(false);
  let scanning = $state(false);
  let dragActive = $state(false);
  let scanError = $state<string | null>(null);
  let scanUnavailable = $state(false);
  let scanProvider = $state<string | null>(null);

  let receiptId = $state<string | null>(null);
  let previewUrl = $state<string | null>(null);
  let previewExpanded = $state(false);
  let lightboxOpen = $state(false);
  let discrepancies = $state<ReceiptDiscrepancy[]>([]);
  let extractedTotalMinor = $state<number | null>(null);
  let extractedSubtotalMinor = $state<number | null>(null);

  // Destination group & fields
  let destinationGroupId = $state<string>(NEW_GROUP_VALUE);
  let newGroupName = $state('');
  let newGroupNameTouched = $state(false);
  let friendNamesInput = $state('');
  let targetMembers = $state<GroupMember[]>([]);
  let loadingMembers = $state(false);

  let title = $state('');
  let expenseDate = $state('');
  let currency = $state('USD');
  let paidByMemberId = $state('');
  let taxInput = $state('');
  let tipInput = $state('');
  let feeInput = $state('');
  let discountInput = $state('');
  let extraChargeMode = $state<ExtraChargeMode>('proportional');
  let items = $state<DraftLineItem[]>([]);

  let submittingMode = $state<'allocate' | 'share' | null>(null);
  let submitError = $state<string | null>(null);

  let fileInputEl = $state<HTMLInputElement | null>(null);
  let cameraInputEl = $state<HTMLInputElement | null>(null);
  let videoEl = $state<HTMLVideoElement | null>(null);

  let cameraActive = $state(false);
  let cameraStarting = $state(false);
  let cameraReady = $state(false);
  let cameraError = $state<string | null>(null);
  let activeMediaStream: MediaStream | null = null;
  let cameraRequestSeq = 0;

  let nextItemKey = 1;
  let memberFetchSeq = 0;

  function makeItem(description = '', qty = '1', amount = ''): DraftLineItem {
    return {
      key: `li-${nextItemKey++}`,
      description,
      qty,
      amount,
    };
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
    if (previewUrl && previewUrl.startsWith('blob:')) {
      URL.revokeObjectURL(previewUrl);
    }
    previewUrl = null;
  }

  function stopCamera(): void {
    cameraRequestSeq++;
    if (activeMediaStream) {
      for (const track of activeMediaStream.getTracks()) {
        track.stop();
      }
      activeMediaStream = null;
    }
    if (videoEl) {
      videoEl.srcObject = null;
    }
    cameraActive = false;
    cameraStarting = false;
    cameraReady = false;
  }

  function isMobileCameraDevice(): boolean {
    if (typeof window === 'undefined' || typeof navigator === 'undefined') return false;
    return (
      window.matchMedia('(pointer: coarse)').matches &&
      /Android|iPhone|iPad|iPod/i.test(navigator.userAgent)
    );
  }

  async function handleTakePhotoClick(): Promise<void> {
    cameraError = null;
    scanError = null;
    if (isMobileCameraDevice()) {
      cameraInputEl?.click();
      return;
    }

    if (
      typeof navigator === 'undefined' ||
      !navigator.mediaDevices ||
      typeof navigator.mediaDevices.getUserMedia !== 'function'
    ) {
      cameraError = 'Camera unavailable or permission denied — choose a photo instead';
      return;
    }

    stopCamera();
    const seq = ++cameraRequestSeq;
    cameraStarting = true;

    try {
      let stream: MediaStream;
      try {
        stream = await navigator.mediaDevices.getUserMedia({
          video: {
            facingMode: 'environment',
            width: { ideal: 1920 },
            height: { ideal: 1080 },
          },
          audio: false,
        });
      } catch (err) {
        if (err instanceof DOMException && err.name === 'OverconstrainedError') {
          stream = await navigator.mediaDevices.getUserMedia({
            video: true,
            audio: false,
          });
        } else {
          throw err;
        }
      }

      if (!open || seq !== cameraRequestSeq || tab !== 'scan') {
        for (const track of stream.getTracks()) {
          track.stop();
        }
        return;
      }

      activeMediaStream = stream;
      cameraReady = false;
      cameraActive = true;
    } catch {
      if (seq === cameraRequestSeq) {
        cameraError = 'Camera unavailable or permission denied — choose a photo instead';
      }
    } finally {
      if (seq === cameraRequestSeq) {
        cameraStarting = false;
      }
    }
  }

  async function snapCameraPhoto(): Promise<void> {
    if (!videoEl || !cameraActive) return;
    const width = videoEl.videoWidth;
    const height = videoEl.videoHeight;
    if (!width || !height) return;

    const canvas = document.createElement('canvas');
    canvas.width = width;
    canvas.height = height;
    const ctx = canvas.getContext('2d');
    if (!ctx) return;
    ctx.drawImage(videoEl, 0, 0, width, height);

    const blob = await new Promise<Blob | null>((resolve) => {
      canvas.toBlob(resolve, 'image/jpeg', 0.92);
    });

    stopCamera();

    if (!blob) {
      cameraError = 'Camera unavailable or permission denied — choose a photo instead';
      return;
    }

    const file = new File([blob], `receipt-${Date.now()}.jpg`, {
      type: 'image/jpeg',
    });
    void processImageFile(file);
  }

  function resolveInitialCurrency(): string {
    const requested = initialCurrency?.trim().toUpperCase();
    if (activeGroup) {
      const allowed =
        activeGroup.available_currencies && activeGroup.available_currencies.length > 0
          ? activeGroup.available_currencies
          : [activeGroup.default_currency];
      if (requested && allowed.includes(requested)) {
        return requested;
      }
      return activeGroup.default_currency || allowed[0] || 'USD';
    }
    if (requested && CURRENCY_LIST.some((c) => c.code === requested)) {
      return requested;
    }
    return 'USD';
  }

  function resolveInitialPaidByMemberId(): string {
    if (!activeGroup) return '';
    if (
      initialPaidByMemberId &&
      activeMembers.some((m) => m.id === initialPaidByMemberId)
    ) {
      return initialPaidByMemberId;
    }
    const me = activeMembers.find((m) => m.user_id === currentUserId);
    return me?.id ?? activeMembers[0]?.id ?? '';
  }

  function resetModalState(): void {
    stopCamera();
    revokePreview();
    tab = initialTab;
    scanComplete = false;
    scanning = false;
    dragActive = false;
    scanError = null;
    scanUnavailable = false;
    scanProvider = null;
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
    newGroupName = defaultGroupNameFor(title, today);
    newGroupNameTouched = false;
    friendNamesInput = '';
    currency = resolveInitialCurrency();
    paidByMemberId = resolveInitialPaidByMemberId();
    taxInput = '';
    tipInput = '';
    feeInput = '';
    discountInput = '';
    extraChargeMode = 'proportional';
    items = [makeItem()];
    submittingMode = null;
    submitError = null;
  }

  let wasOpen = false;
  $effect(() => {
    if (open && !wasOpen) {
      wasOpen = true;
      resetModalState();
    } else if (!open && wasOpen) {
      wasOpen = false;
      stopCamera();
      revokePreview();
    }
  });

  // Bind live camera MediaStream to video element whenever viewfinder mounts
  $effect(() => {
    if (cameraActive && videoEl && activeMediaStream) {
      if (videoEl.srcObject !== activeMediaStream) {
        videoEl.srcObject = activeMediaStream;
      }
      void videoEl.play().catch(() => {});
    }
  });

  // Guarantee camera tracks stop cleanly if modal unmounts
  $effect(() => {
    return () => {
      stopCamera();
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
      targetMembers = activeMembers;
      const me = activeMembers.find((m) => m.user_id === currentUserId);
      if (!paidByMemberId || !activeMembers.some((m) => m.id === paidByMemberId)) {
        paidByMemberId = me?.id ?? activeMembers[0]?.id ?? '';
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
        targetMembers = res.members;
        const me = res.members.find((m) => m.user_id === currentUserId);
        paidByMemberId = me?.id ?? res.members[0]?.id ?? '';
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

  // Constrain currency when switching to an existing group
  $effect(() => {
    if (!open) return;
    if (selectedGroup) {
      const allowed =
        selectedGroup.available_currencies && selectedGroup.available_currencies.length > 0
          ? selectedGroup.available_currencies
          : [selectedGroup.default_currency];
      if (!allowed.includes(currency)) {
        currency = selectedGroup.default_currency || allowed[0] || 'USD';
      }
    }
  });

  // Keep auto-suggested group name updated until user edits it manually
  $effect(() => {
    if (!newGroupNameTouched) {
      newGroupName = defaultGroupNameFor(title, expenseDate);
    }
  });

  let groupOptions = $derived<PopoverSelectOption[]>([
    {
      value: NEW_GROUP_VALUE,
      label: '+ Create new group',
      sublabel: 'Start a fresh group from this receipt',
    },
    ...groups.map((g) => ({
      value: g.id,
      label: g.name,
      badge: g.default_currency,
      dotColor: getGroupColor(g.id),
    })),
  ]);

  let allowedCurrencyCodes = $derived.by(() => {
    if (selectedGroup) {
      const raw =
        selectedGroup.available_currencies && selectedGroup.available_currencies.length > 0
          ? selectedGroup.available_currencies
          : [selectedGroup.default_currency];
      const unique = Array.from(new Set(raw.map((c) => c.trim().toUpperCase()).filter(Boolean)));
      return unique.length > 0 ? unique : ['USD'];
    }
    return CURRENCY_LIST.map((c) => c.code);
  });

  let currencyOptions = $derived<PopoverSelectOption[]>(
    allowedCurrencyCodes.map((code) => {
      const info = getCurrencyInfo(code);
      return {
        value: info.code,
        label: info.code,
        sublabel: info.name,
        badge: info.symbol.trim(),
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

  let currencySymbol = $derived(getCurrencyInfo(currency).symbol.trim());
  let currencyDecimals = $derived(getCurrencyInfo(currency).decimals);

  // Live exact-integer totals
  let parsedItems = $derived.by(() => {
    const valid: CreateItemPayload[] = [];
    let subtotal = 0;
    let invalidRowCount = 0;

    for (const row of items) {
      const desc = row.description.trim();
      const hasAny = desc !== '' || row.amount.trim() !== '';
      if (!hasAny) continue;

      const qtyMilli = parseQuantityToMilli(row.qty);
      const amtMinor = parseToMinor(row.amount, currency);
      if (!desc || !qtyMilli || amtMinor === null || amtMinor <= 0) {
        invalidRowCount++;
        continue;
      }
      subtotal += amtMinor;
      valid.push({
        description: desc,
        quantity_milli: qtyMilli,
        amount_minor: amtMinor,
      });
    }

    return { valid, subtotal, invalidRowCount };
  });

  let parsedTaxMinor = $derived(
    taxInput.trim() === '' ? 0 : (parseToMinor(taxInput, currency) ?? -1),
  );
  let parsedTipMinor = $derived(
    tipInput.trim() === '' ? 0 : (parseToMinor(tipInput, currency) ?? -1),
  );
  let parsedFeeMinor = $derived(
    feeInput.trim() === '' ? 0 : (parseToMinor(feeInput, currency) ?? -1),
  );
  let parsedDiscountMinor = $derived(
    discountInput.trim() === '' ? 0 : (parseToMinor(discountInput, currency) ?? -1),
  );

  let extrasValid = $derived(
    parsedTaxMinor >= 0 &&
      parsedTipMinor >= 0 &&
      parsedFeeMinor >= 0 &&
      parsedDiscountMinor >= 0,
  );

  let computedTotalMinor = $derived(
    extrasValid
      ? parsedItems.subtotal +
          parsedTaxMinor +
          parsedTipMinor +
          parsedFeeMinor -
          parsedDiscountMinor
      : 0,
  );

  let showReviewForm = $derived(tab === 'manual' || scanComplete);

  let canSubmit = $derived(
    showReviewForm &&
      !scanning &&
      submittingMode === null &&
      title.trim().length > 0 &&
      parsedItems.valid.length > 0 &&
      parsedItems.invalidRowCount === 0 &&
      extrasValid &&
      computedTotalMinor > 0 &&
      (destinationGroupId !== NEW_GROUP_VALUE || newGroupName.trim().length > 0),
  );

  async function processImageFile(rawFile: File): Promise<void> {
    if (!rawFile) return;
    stopCamera();
    cameraError = null;
    scanError = null;
    scanUnavailable = false;
    submitError = null;
    scanning = true;

    revokePreview();
    previewUrl = URL.createObjectURL(rawFile);

    try {
      const compressed = await compressReceiptImage(rawFile);
      const scanRes = await api.receipts.scan(compressed, {
        group_id: selectedGroup?.id,
        currency,
      });

      receiptId = scanRes.receipt_id;
      scanProvider = scanRes.provider || null;
      discrepancies = scanRes.discrepancies ?? scanRes.extraction?.discrepancies ?? [];

      const ext = scanRes.extraction;
      if (ext) {
        const extCurrency = (ext.currency || '').trim().toUpperCase();
        if (extCurrency) {
          if (selectedGroup) {
            const allowed = selectedGroup.available_currencies ?? [
              selectedGroup.default_currency,
            ];
            if (allowed.includes(extCurrency)) {
              currency = extCurrency;
            }
          } else if (CURRENCY_LIST.some((c) => c.code === extCurrency)) {
            currency = extCurrency;
          }
        }

        if (!title.trim()) {
          title = (ext.merchant || ext.description || '').trim() || 'Receipt';
        }
        if (ext.expense_date && /^\d{4}-\d{2}-\d{2}$/.test(ext.expense_date)) {
          expenseDate = ext.expense_date;
        }

        extractedSubtotalMinor = ext.extracted_subtotal_minor ?? null;
        extractedTotalMinor = ext.extracted_total_minor ?? null;

        taxInput = ext.tax_minor > 0 ? minorToInputString(ext.tax_minor, currency) : '';
        tipInput = ext.tip_minor > 0 ? minorToInputString(ext.tip_minor, currency) : '';
        feeInput = ext.fee_minor > 0 ? minorToInputString(ext.fee_minor, currency) : '';
        discountInput =
          ext.discount_minor > 0 ? minorToInputString(ext.discount_minor, currency) : '';

        if (ext.items && ext.items.length > 0) {
          items = ext.items.map((it) =>
            makeItem(
              it.description,
              formatQuantityMilli(it.quantity_milli || QUANTITY_SCALE),
              minorToInputString(it.amount_minor, currency),
            ),
          );
        } else {
          items = [makeItem()];
        }
      }

      scanComplete = true;
    } catch (err) {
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
      scanning = false;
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
    const file = e.dataTransfer?.files?.[0];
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

  function parseFriendNames(raw: string): string[] {
    const seen = new Set<string>();
    const out: string[] = [];
    for (const part of raw.split(/[,\r\n]+/)) {
      const trimmed = part.trim();
      if (!trimmed) continue;
      const lower = trimmed.toLowerCase();
      if (seen.has(lower)) continue;
      seen.add(lower);
      out.push(trimmed);
    }
    return out;
  }

  async function copyClaimLinkUrl(token: string): Promise<void> {
    const url = `${window.location.origin}/claim/${token}`;
    try {
      await navigator.clipboard.writeText(url);
    } catch {
      const ta = document.createElement('textarea');
      ta.value = url;
      ta.style.position = 'fixed';
      ta.style.opacity = '0';
      document.body.appendChild(ta);
      ta.select();
      document.execCommand('copy');
      document.body.removeChild(ta);
    }
  }

  async function handleSubmit(createShareLink: boolean): Promise<void> {
    if (!canSubmit) return;
    submittingMode = createShareLink ? 'share' : 'allocate';
    submitError = null;

    try {
      const payload: CreateReceiptFirstPayload = {
        title: title.trim(),
        expense_date: expenseDate || undefined,
        currency,
        extra_charge_mode: extraChargeMode,
        tax_minor: parsedTaxMinor,
        tip_minor: parsedTipMinor,
        fee_minor: parsedFeeMinor,
        discount_minor: parsedDiscountMinor,
        items: parsedItems.valid,
        receipt_id: receiptId,
        finalize: false,
        create_share_link: createShareLink,
      };

      if (destinationGroupId === NEW_GROUP_VALUE) {
        payload.group_name = newGroupName.trim();
        const friends = parseFriendNames(friendNamesInput);
        if (friends.length > 0) {
          payload.initial_members = friends;
        }
      } else {
        payload.group_id = destinationGroupId;
        if (paidByMemberId) {
          payload.paid_by_member_id = paidByMemberId;
        }
      }

      const result = await api.receipts.createExpense(payload);

      if (createShareLink && result.share_link?.token) {
        await copyClaimLinkUrl(result.share_link.token);
        toast.success('Itemized expense created & claim link copied');
      } else {
        toast.success(`Created "${result.expense.title}"`);
      }

      await onCreated(result);
      onClose();
    } catch (err) {
      submitError = extractErrorMessage(err, 'Could not create itemized expense');
    } finally {
      submittingMode = null;
    }
  }
</script>

<Modal
  {open}
  {onClose}
  size="lg"
  title="Scan receipt or itemize"
  subtitle="Extract line items with AI or enter them manually, then allocate or send a claim link."
>
  <div class="srm-root">
    <!-- Top Mode Switcher -->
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
          stopCamera();
          cameraError = null;
          tab = 'manual';
        }}
      >
        <Icon name="receipt" size={13} />
        <span>Enter manually</span>
      </button>
    </div>

    <!-- Hidden File Inputs -->
    <input
      bind:this={fileInputEl}
      type="file"
      accept="image/*"
      class="sr-only"
      onchange={handleFileSelected}
    />
    <input
      bind:this={cameraInputEl}
      type="file"
      accept="image/*"
      capture="environment"
      class="sr-only"
      onchange={handleFileSelected}
    />

    <!-- STEP 1: Scan Dropzone (when on scan tab and not yet scanned) -->
    {#if tab === 'scan' && !scanComplete}
      <div
        class="srm-dropzone {dragActive ? 'drag-active' : ''} {scanning ? 'busy' : ''} {cameraActive ? 'camera-open' : ''}"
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
            <span class="srm-spin-badge">
              <Icon name="sparkles" size={18} />
            </span>
            <p class="srm-scan-title">Extracting line items…</p>
            <p class="srm-scan-sub">
              Compressing photo and reading items, tax, and tip.
            </p>
          </div>
        {:else if cameraActive}
          <div class="srm-camera-viewfinder">
            <div class="srm-video-frame">
              <video
                bind:this={videoEl}
                class="srm-video"
                autoplay
                playsinline
                muted
                onloadedmetadata={() => {
                  cameraReady = true;
                }}
                oncanplay={() => {
                  cameraReady = true;
                }}
              ></video>
            </div>
            <div class="srm-camera-controls">
              <button
                type="button"
                class="btn"
                onclick={stopCamera}
              >
                Cancel
              </button>
              <button
                type="button"
                class="btn btn-primary"
                disabled={!cameraReady}
                onclick={() => void snapCameraPhoto()}
              >
                <Icon name="camera" size={13} />
                <span>Snap photo</span>
              </button>
            </div>
          </div>
        {:else}
          <span class="srm-upload-icon">
            <Icon name="upload" size={19} />
          </span>
          <p class="srm-drop-title">Drop a receipt photo here</p>
          <p class="srm-drop-sub">
            JPEG, PNG, or WebP · automatically resized before upload
          </p>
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
              disabled={cameraStarting}
              onclick={() => void handleTakePhotoClick()}
            >
              <Icon name="camera" size={13} />
              <span>{cameraStarting ? 'Opening camera…' : 'Take photo'}</span>
            </button>
          </div>
          {#if cameraError}
            <p class="srm-camera-error" role="alert">
              <Icon name="alert-circle" size={13} />
              <span>{cameraError}</span>
            </p>
          {/if}
        {/if}
      </div>

      {#if scanError}
        <div class="srm-alert {scanUnavailable ? 'warn' : 'error'}" role="alert">
          <div class="srm-alert-head">
            <Icon name="alert-triangle" size={14} />
            <span>{scanUnavailable ? 'Scanner not configured' : 'Scan failed'}</span>
          </div>
          <p class="srm-alert-msg">{scanError}</p>
          <div class="srm-alert-actions">
            <button
              type="button"
              class="btn btn-sm btn-primary"
              onclick={() => {
                tab = 'manual';
                previewExpanded = Boolean(previewUrl);
              }}
            >
              Enter items manually instead
            </button>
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
      <!-- Discrepancy Banner (never hide or silently adjust numbers) -->
      {#if discrepancies.length > 0}
        <div class="srm-alert warn" role="alert">
          <div class="srm-alert-head">
            <Icon name="alert-triangle" size={14} />
            <span>
              Check receipt math ({discrepancies.length} {discrepancies.length === 1 ? 'note' : 'notes'})
            </span>
          </div>
          <ul class="srm-disc-list">
            {#each discrepancies as disc, i (`${disc.code}-${i}`)}
              <li class="srm-disc-item {disc.severity === 'error' ? 'severe' : ''}">
                {disc.message}
              </li>
            {/each}
          </ul>
          {#if extractedSubtotalMinor !== null || extractedTotalMinor !== null}
            <div class="srm-disc-meta mono-num">
              {#if extractedSubtotalMinor !== null}
                <span>Receipt subtotal: {formatMinor(extractedSubtotalMinor, currency)}</span>
              {/if}
              {#if extractedTotalMinor !== null}
                <span>Receipt total: {formatMinor(extractedTotalMinor, currency)}</span>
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
                disabled={scanning}
                onclick={() => fileInputEl?.click()}
              >
                Rescan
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
        <div class="srm-grid-2">
          <div class="srm-field">
            <span class="srm-label">Group</span>
            <PopoverSelect
              options={groupOptions}
              value={destinationGroupId}
              onSelect={(val) => {
                destinationGroupId = val;
              }}
              searchable={groups.length > 5}
              ariaLabel="Destination group"
              minWidth={220}
            />
          </div>

          <div class="srm-field">
            <span class="srm-label">Currency</span>
            <PopoverSelect
              options={currencyOptions}
              value={currency}
              onSelect={(val) => {
                currency = val;
              }}
              searchable={currencyOptions.length > 6}
              ariaLabel="Receipt currency"
              minWidth={150}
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
              <label class="srm-label" for="srm-friends">
                Friends (optional, comma-separated)
              </label>
              <input
                id="srm-friends"
                type="text"
                class="input"
                bind:value={friendNamesInput}
                placeholder="Alex, Joe, Bob — or leave blank and send a claim link"
                autocomplete="off"
              />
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
              searchable={memberOptions.length > 6}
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
                inputmode="decimal"
                class="input mono-num srm-item-qty"
                bind:value={row.qty}
                placeholder="1"
                title="Quantity (e.g. 1, 4, 1.5)"
                aria-label="Item {idx + 1} quantity"
              />
              <div class="srm-money-cell">
                <span class="srm-sym">{currencySymbol}</span>
                <input
                  type="text"
                  inputmode="decimal"
                  class="srm-money-input mono-num"
                  bind:value={row.amount}
                  placeholder={currencyDecimals === 0 ? '0' : '0.00'}
                  aria-label="Item {idx + 1} total price"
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
          {/each}
        </div>

        <button type="button" class="srm-add-row-btn" onclick={addItemRow}>
          <Icon name="plus" size={12} />
          <span>Add line item</span>
        </button>
      </div>

      <!-- Tax, Tip, Fee, Discount & Extra Charge Mode -->
      <div class="srm-extras-grid">
        <label class="srm-field">
          <span class="srm-label">Tax</span>
          <div class="srm-money-cell">
            <span class="srm-sym">{currencySymbol}</span>
            <input
              type="text"
              inputmode="decimal"
              class="srm-money-input mono-num"
              bind:value={taxInput}
              placeholder={currencyDecimals === 0 ? '0' : '0.00'}
            />
          </div>
        </label>

        <label class="srm-field">
          <span class="srm-label">Tip</span>
          <div class="srm-money-cell">
            <span class="srm-sym">{currencySymbol}</span>
            <input
              type="text"
              inputmode="decimal"
              class="srm-money-input mono-num"
              bind:value={tipInput}
              placeholder={currencyDecimals === 0 ? '0' : '0.00'}
            />
          </div>
        </label>

        <label class="srm-field">
          <span class="srm-label">Fees</span>
          <div class="srm-money-cell">
            <span class="srm-sym">{currencySymbol}</span>
            <input
              type="text"
              inputmode="decimal"
              class="srm-money-input mono-num"
              bind:value={feeInput}
              placeholder={currencyDecimals === 0 ? '0' : '0.00'}
            />
          </div>
        </label>

        <label class="srm-field">
          <span class="srm-label">Discount</span>
          <div class="srm-money-cell">
            <span class="srm-sym">-{currencySymbol}</span>
            <input
              type="text"
              inputmode="decimal"
              class="srm-money-input mono-num"
              bind:value={discountInput}
              placeholder={currencyDecimals === 0 ? '0' : '0.00'}
            />
          </div>
        </label>
      </div>

      <!-- Extra Charge Mode + Live Computed Total Bar -->
      <div class="srm-summary-bar">
        <div class="srm-mode-row">
          <span class="srm-mode-label">Tax &amp; tip split</span>
          <div class="srm-seg" role="radiogroup" aria-label="Tax and tip split mode">
            <button
              type="button"
              role="radio"
              aria-checked={extraChargeMode === 'proportional'}
              class="srm-seg-btn {extraChargeMode === 'proportional' ? 'active' : ''}"
              onclick={() => (extraChargeMode = 'proportional')}
            >
              Proportional
            </button>
            <button
              type="button"
              role="radio"
              aria-checked={extraChargeMode === 'equal'}
              class="srm-seg-btn {extraChargeMode === 'equal' ? 'active' : ''}"
              onclick={() => (extraChargeMode = 'equal')}
            >
              Equal
            </button>
          </div>
        </div>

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

      {#if submitError}
        <p class="srm-inline-error" role="alert">{submitError}</p>
      {/if}
    {/if}
  </div>

  {#snippet footer()}
    <button
      type="button"
      class="btn"
      disabled={submittingMode !== null}
      onclick={onClose}
    >
      Cancel
    </button>

    {#if showReviewForm}
      <button
        type="button"
        class="btn"
        disabled={!canSubmit}
        onclick={() => void handleSubmit(false)}
      >
        {submittingMode === 'allocate' ? 'Creating…' : 'Create & Allocate'}
      </button>
      <button
        type="button"
        class="btn btn-primary"
        disabled={!canSubmit}
        onclick={() => void handleSubmit(true)}
      >
        <Icon name="link" size={13} />
        <span>
          {submittingMode === 'share' ? 'Creating…' : 'Create & Copy Claim Link'}
        </span>
      </button>
    {/if}
  {/snippet}
</Modal>

<!-- Receipt Zoom Lightbox -->
{#if previewUrl}
  <Modal
    open={lightboxOpen}
    onClose={() => (lightboxOpen = false)}
    size="lg"
    title="Receipt photo"
  >
    <div class="srm-lightbox-body">
      <img src={previewUrl} alt="Full size receipt" class="srm-lightbox-img" />
    </div>
  </Modal>
{/if}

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

  .srm-dropzone.camera-open {
    padding: 14px;
    border-style: solid;
    border-color: var(--border-hairline);
    background: var(--bg-sidebar);
  }

  .srm-camera-viewfinder {
    width: 100%;
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 10px;
  }

  .srm-video-frame {
    width: 100%;
    max-height: 320px;
    aspect-ratio: 16 / 10;
    border-radius: var(--radius-md);
    overflow: hidden;
    background: #111827;
    border: 1px solid var(--border-hairline);
    display: flex;
    align-items: center;
    justify-content: center;
  }

  .srm-video {
    width: 100%;
    height: 100%;
    object-fit: cover;
    display: block;
  }

  .srm-camera-controls {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 8px;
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

  .srm-drop-sub,
  .srm-scan-sub {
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
    gap: 6px;
    padding: 8px 0;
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
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  .srm-mode-row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 8px;
  }

  .srm-mode-label {
    font-size: 11.5px;
    font-weight: 500;
    color: var(--ink-secondary);
  }

  .srm-seg {
    display: inline-flex;
    padding: 2px;
    border-radius: var(--radius-sm);
    background: var(--bg-subtle);
    border: 1px solid var(--border-hairline);
    gap: 2px;
  }

  .srm-seg-btn {
    height: 22px;
    padding: 0 8px;
    border-radius: var(--radius-xs);
    font-size: 11px;
    font-weight: 500;
    color: var(--ink-secondary);
  }

  .srm-seg-btn.active {
    background: var(--bg-canvas);
    color: var(--ink-primary);
    box-shadow: var(--shadow-xs);
  }

  .srm-total-row {
    display: flex;
    align-items: baseline;
    justify-content: space-between;
    gap: 10px;
    padding-top: 7px;
    border-top: 1px solid var(--border-subtle);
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

  .srm-inline-error {
    font-size: 12px;
    color: var(--neg-ink);
    background: var(--neg-bg);
    border: 1px solid var(--neg-border);
    border-radius: var(--radius-sm);
    padding: 7px 10px;
  }

  .srm-lightbox-body {
    display: flex;
    justify-content: center;
    background: var(--bg-sidebar);
    border-radius: var(--radius-md);
    padding: 8px;
  }

  .srm-lightbox-img {
    max-width: 100%;
    max-height: 70vh;
    object-fit: contain;
    border-radius: var(--radius-sm);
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
</style>
