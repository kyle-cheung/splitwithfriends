<script lang="ts">
  import AuthView from './AuthView.svelte';
  import Modal from './Modal.svelte';

  interface Props {
    open: boolean;
    onClose: () => void;
    initialMode?: 'login' | 'register';
    title?: string;
    subtitle?: string;
    nextPath?: string;
    onAuthenticated?: () => void;
  }

  let {
    open,
    onClose,
    initialMode = 'login',
    title = 'Sign in to SplitWithFriends',
    subtitle = 'Track shared expenses, receipts, and balances cleanly.',
    nextPath,
    onAuthenticated,
  }: Props = $props();

  function handleAuthenticated(): void {
    onAuthenticated?.();
    onClose();
  }
</script>

<Modal {open} {onClose} {title} {subtitle} size="sm">
  <AuthView
    embedded
    frameless
    {initialMode}
    {nextPath}
    onAuthenticated={handleAuthenticated}
  />
</Modal>
