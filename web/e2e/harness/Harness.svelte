<script lang="ts">
  import { flushSync } from 'svelte';
  import DiscardPrompt from '../../src/lib/components/DiscardPrompt.svelte';
  import Modal from '../../src/lib/components/Modal.svelte';
  import Sheet from '../../src/lib/components/Sheet.svelte';

  let first = $state(false);
  let second = $state(false);
  let modal = $state(false);
  let text = $state('');
  let saving = $state(false);
  let modalText = $state('');

  function openFirst(): void {
    text = '';
    saving = false;
    first = true;
  }

  /** What iOS needs to raise the keyboard: the field focused before the tap's own call stack ends. */
  function openInTap(e: MouseEvent): void {
    const trigger = e.currentTarget as HTMLElement;
    flushSync(openFirst);
    trigger.dataset.focused = document.activeElement?.getAttribute('aria-label') ?? '';
  }

  /** The same two steps as LegalLinks. */
  function goToRoute(): void {
    window.history.pushState({}, '', '/elsewhere');
    window.dispatchEvent(new PopStateEvent('popstate'));
    first = false;
  }
</script>

<main style="padding-top: 80px">
  <button type="button" class="btn" onclick={openFirst}>Open first</button>
  <button type="button" class="btn" onclick={openInTap}>Open in tap</button>
  <button type="button" class="btn" onclick={() => (modal = true)}>Open modal</button>
  <div style="height: 2000px">Tall page</div>
</main>

<Sheet open={first} onClose={() => (first = false)} title="First sheet" dirty={text !== ''} busy={saving}>
  {#snippet children({ close })}
    <input class="input" aria-label="First field" data-autofocus bind:value={text} />
    <button type="button" class="btn" onclick={() => (second = true)}>Open second</button>
    <button
      type="button"
      class="btn"
      onclick={() => {
        first = false;
        second = true;
      }}>Swap for second</button
    >
    <button type="button" class="btn" onclick={goToRoute}>Go to another page</button>
    <button type="button" class="btn" onclick={() => (saving = true)}>Start saving</button>
    <button type="button" class="btn" onclick={() => (first = false)}>Finish saving</button>
    <button type="button" class="btn" onclick={close}>Cancel</button>
    {#each { length: 30 }, i}
      <p style="height: 40px">Row {i}</p>
    {/each}
    <input class="input" aria-label="Last field" />
  {/snippet}
  {#snippet footer()}
    <button type="button" class="btn btn-primary">Save</button>
  {/snippet}
</Sheet>

<Sheet open={second} onClose={() => (second = false)} title="Second sheet">
  <p>Second content</p>
</Sheet>

<Modal open={modal} onClose={() => (modal = false)} mobile="sheet" dirty={modalText !== ''} title="Dialog or sheet">
  <input class="input" aria-label="Modal field" bind:value={modalText} />
  {#snippet footer({ close })}
    <button type="button" class="btn" onclick={close}>Cancel</button>
  {/snippet}
</Modal>

<DiscardPrompt />
