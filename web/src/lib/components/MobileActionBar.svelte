<!-- Phone-only glass bar floating over the expense list. Its parent must be positioned. -->
<script lang="ts">
  import { tick } from 'svelte';
  import GlassButton from './glass/GlassButton.svelte';
  import GlassSurface from './glass/GlassSurface.svelte';
  import Icon from './Icon.svelte';

  interface Props {
    /** True while a sheet, drawer or dialog is open. */
    hidden?: boolean;
    /** Show at every width. The landing page's demo phone uses it. */
    forceMobile?: boolean;
    /** Accessible label for the camera/receipt button. */
    scanLabel?: string;
    onScan: () => void;
    /** Must focus the title field before returning: iOS only opens the keyboard inside the tap's call stack. */
    onAdd: () => void;
    onBalances: () => void;
  }

  let {
    hidden = false,
    forceMobile = false,
    scanLabel = 'Scan receipt',
    onScan,
    onAdd,
    onBalances,
  }: Props = $props();

  // iOS doesn't focus a tapped button, so an overlay can't tell what opened it. Remember it here instead.
  let opener: HTMLElement | null = null;

  function run(event: MouseEvent, action: () => void): void {
    opener = event.currentTarget as HTMLElement;
    action();
  }

  $effect(() => {
    if (hidden || !opener) return;
    const target = opener;
    opener = null;
    // The landing demo's autoplay opens and closes sheets on its own; never pull page focus into the phone.
    if (forceMobile) return;
    void tick().then(() => {
      const active = document.activeElement;
      // Leave focus alone if the closing overlay already put it somewhere useful
      if (!active || active === document.body || active.closest('[inert]')) {
        target.focus({ preventScroll: true });
      }
    });
  });
</script>

<div
  class={['mobile-action-bar', { 'is-hidden': hidden, 'force-mobile': forceMobile }]}
  role="group"
  aria-label="Group actions"
  inert={hidden}
>
  <div class="mab-circle">
    <GlassSurface>
      <button
        type="button"
        class="mab-icon-btn"
        aria-label={scanLabel}
        aria-haspopup="dialog"
        data-demo="bar-scan"
        onclick={(e) => run(e, onScan)}
      >
        <Icon name="camera" size={22} strokeWidth={1.9} />
      </button>
    </GlassSurface>
  </div>

  <div class="mab-add">
    <GlassButton aria-haspopup="dialog" data-demo="bar-add" onclick={(e) => run(e, onAdd)}>
      <Icon name="plus" size={19} strokeWidth={2.1} />
      <span>Add an expense</span>
    </GlassButton>
  </div>

  <div class="mab-circle">
    <GlassSurface>
      <button
        type="button"
        class="mab-icon-btn"
        aria-label="Balances"
        aria-haspopup="dialog"
        data-demo="bar-balances"
        onclick={(e) => run(e, onBalances)}
      >
        <Icon name="scale" size={22} strokeWidth={1.9} />
      </button>
    </GlassSurface>
  </div>
</div>

<style>
  .mobile-action-bar {
    position: absolute;
    left: calc(14px + env(safe-area-inset-left, 0px));
    right: calc(14px + env(safe-area-inset-right, 0px));
    bottom: var(--mobile-bar-gap);
    z-index: var(--z-bulkbar);
    display: flex;
    align-items: center;
    gap: 10px;
    /* Taps between the buttons reach the list */
    pointer-events: none;
  }

  .mobile-action-bar.is-hidden {
    visibility: hidden;
  }

  @media (min-width: 768px) {
    .mobile-action-bar:not(.force-mobile) {
      display: none;
    }
  }

  .mab-circle,
  .mab-add {
    height: var(--mobile-bar-height);
    pointer-events: auto;
  }

  .mab-circle {
    /* White enough that rows scrolling behind don't tangle with the icon */
    --glass-fill: 0.84;
    flex-shrink: 0;
    width: var(--mobile-bar-height);
    transition: transform 150ms var(--ease-out);
  }

  .mab-circle:active {
    transform: scale(0.96);
  }

  .mab-icon-btn {
    position: absolute;
    inset: 0;
    display: flex;
    align-items: center;
    justify-content: center;
    border-radius: inherit;
    color: var(--ink-primary);
  }

  .mab-add {
    flex: 1;
    min-width: 0;
  }

  .mab-add :global(.glass-button) {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 8px;
    width: 100%;
    height: 100%;
    padding: 0 12px;
    font-size: 16px;
  }

  /* The label alone fills the button on the narrowest phones */
  @media (max-width: 359px) {
    .mab-add :global(.glass-button svg) {
      display: none;
    }
  }

  @media (prefers-reduced-motion: reduce) {
    .mab-circle {
      transition: none;
    }
  }
</style>
