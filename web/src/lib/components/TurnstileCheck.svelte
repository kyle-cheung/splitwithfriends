<script lang="ts">
  import { onMount } from 'svelte';
  import { TurnstileWidget } from '../turnstile';

  interface Props {
    siteKey: string;
  }

  let { siteKey }: Props = $props();

  let box: HTMLDivElement;
  let widget: TurnstileWidget | null = null;

  onMount(() => {
    widget = new TurnstileWidget(box, siteKey);
    return () => widget?.destroy();
  });

  export function getToken(): Promise<string> {
    if (!widget) throw new Error('Turnstile check is not mounted');
    return widget.getToken();
  }

  export function reset(): void {
    widget?.reset();
  }
</script>

<!-- Takes no room unless Turnstile asks the person to do something. -->
<div class="turnstile-box" bind:this={box}></div>

<style>
  .turnstile-box {
    text-align: center;
  }
</style>
