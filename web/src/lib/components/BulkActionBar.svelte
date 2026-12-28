<script lang="ts">
  import Icon from './Icon.svelte';
  import PopoverSelect, { type PopoverSelectOption } from './PopoverSelect.svelte';
  import { getCurrencyInfo } from '../currency';
  import type { GroupMember } from '../types';

  interface Props {
    selectedCount: number;
    availableCurrencies: string[];
    members: GroupMember[];
    currentMemberId?: string | null;
    busy?: boolean;
    onClear: () => void;
    onSetCurrency: (currency: string) => void | Promise<void>;
    onSetPaidBy: (memberId: string) => void | Promise<void>;
    onSplitEquallyAll: () => void | Promise<void>;
    onDelete: () => void | Promise<void>;
  }

  let {
    selectedCount,
    availableCurrencies,
    members,
    currentMemberId = null,
    busy = false,
    onClear,
    onSetCurrency,
    onSetPaidBy,
    onSplitEquallyAll,
    onDelete,
  }: Props = $props();

  let currencyOptions = $derived<PopoverSelectOption[]>(
    Array.from(
      new Set(
        (availableCurrencies.length > 0 ? availableCurrencies : ['USD'])
          .map((c) => c.trim().toUpperCase())
          .filter(Boolean),
      ),
    ).map((code) => {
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
    members.map((m) => ({
      value: m.id,
      label: m.id === currentMemberId ? `${m.display_name} (you)` : m.display_name,
      sublabel: m.user_id ? undefined : 'Unclaimed',
    })),
  );
</script>

{#if selectedCount > 0}
  <div class="bulk-dock" role="region" aria-label="Bulk expense actions">
    <div class="bulk-pill">
      <div class="bulk-count">
        <span class="bulk-count-num mono-num">{selectedCount}</span>
        <span>selected</span>
      </div>

      <button
        type="button"
        class="bulk-clear-btn"
        disabled={busy}
        onclick={onClear}
        title="Clear selection (Esc)"
      >
        <span>Clear</span>
        <kbd>Esc</kbd>
      </button>

      <div class="bulk-sep" aria-hidden="true"></div>

      <div class="bulk-actions">
        <PopoverSelect
          options={currencyOptions}
          value=""
          placeholder="Set currency"
          compact
          disabled={busy}
          searchable={currencyOptions.length > 6}
          ariaLabel="Bulk set currency"
          minWidth={154}
          onSelect={(currency) => {
            void onSetCurrency(currency);
          }}
        />

        <PopoverSelect
          options={memberOptions}
          value=""
          placeholder="Set paid by"
          compact
          disabled={busy}
          searchable={members.length > 6}
          ariaLabel="Bulk set paid by"
          minWidth={168}
          onSelect={(memberId) => {
            void onSetPaidBy(memberId);
          }}
        />

        <button
          type="button"
          class="btn btn-sm bulk-equal-btn"
          disabled={busy}
          onclick={() => void onSplitEquallyAll()}
        >
          <Icon name="split" size={12} />
          <span>Split equally (all)</span>
        </button>

        <button
          type="button"
          class="btn btn-sm bulk-delete-btn"
          disabled={busy}
          onclick={() => void onDelete()}
        >
          <Icon name="trash" size={12} />
          <span>Delete</span>
        </button>
      </div>
    </div>
  </div>
{/if}

<style>
  .bulk-dock {
    position: sticky;
    bottom: 16px;
    z-index: var(--z-bulkbar);
    display: flex;
    justify-content: center;
    padding: 0 16px;
    pointer-events: none;
    margin-top: -56px;
  }

  .bulk-pill {
    pointer-events: auto;
    display: inline-flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 8px;
    max-width: 100%;
    padding: 6px 10px;
    border-radius: 12px;
    background: var(--bg-canvas);
    border: 1px solid var(--border-hairline);
    box-shadow:
      0 14px 32px -8px rgba(15, 23, 42, 0.16),
      0 2px 8px rgba(15, 23, 42, 0.06);
    animation: bulkSlideUp 150ms var(--ease-out);
  }

  @keyframes bulkSlideUp {
    from {
      opacity: 0;
      transform: translateY(8px) scale(0.98);
    }
    to {
      opacity: 1;
      transform: translateY(0) scale(1);
    }
  }

  .bulk-count {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    font-size: 12px;
    font-weight: 600;
    color: var(--ink-primary);
    padding-left: 2px;
  }

  .bulk-count-num {
    display: inline-flex;
    align-items: center;
    justify-content: center;
    min-width: 20px;
    height: 20px;
    padding: 0 5px;
    border-radius: var(--radius-xs);
    background: var(--action-primary);
    color: var(--ink-inverse);
    font-size: 11px;
  }

  .bulk-clear-btn {
    display: inline-flex;
    align-items: center;
    gap: 5px;
    height: 26px;
    padding: 0 6px;
    border-radius: var(--radius-sm);
    font-size: 12px;
    color: var(--ink-secondary);
    transition: background var(--dur-fast) ease, color var(--dur-fast) ease;
  }

  .bulk-clear-btn:hover:not(:disabled) {
    background: var(--bg-hover);
    color: var(--ink-primary);
  }

  .bulk-sep {
    width: 1px;
    height: 18px;
    background: var(--border-hairline);
  }

  .bulk-actions {
    display: inline-flex;
    align-items: center;
    flex-wrap: wrap;
    gap: 6px;
  }

  .bulk-equal-btn {
    background: var(--bg-subtle);
    border-color: transparent;
    color: var(--ink-secondary);
  }

  .bulk-equal-btn:hover:not(:disabled) {
    background: var(--bg-hover);
    border-color: var(--border-hairline);
    color: var(--ink-primary);
  }

  .bulk-delete-btn {
    background: var(--neg-bg);
    border-color: var(--neg-border);
    color: var(--neg-ink);
  }

  .bulk-delete-btn:hover:not(:disabled) {
    background: #ffe4e6;
    border-color: #fda4af;
    color: #be123c;
  }

  @media (max-width: 767px) {
    .bulk-dock {
      bottom: 10px;
      padding: 0 10px;
    }

    .bulk-sep {
      display: none;
    }
  }
</style>
