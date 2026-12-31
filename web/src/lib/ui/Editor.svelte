<script lang="ts">
  // A form that is too long for a Dialog. It covers a phone, and its button stays in view.
  import { untrack, type Snippet } from 'svelte';
  import { questions } from '$lib/questions.svelte';
  import { router } from '$lib/router.svelte';
  import { toasts } from '$lib/toasts.svelte';
  import Button from './Button.svelte';
  import Modal from './Modal.svelte';
  import ToastList from './ToastList.svelte';

  interface Props {
    title: string;
    /** The button, such as "Save scene". */
    action: string;
    busy?: boolean;
    disabled?: boolean;
    /** Whether people would lose something. Then Escape and a tap beside the form ask first. */
    changed: boolean;
    onsave: () => unknown;
    onclose: () => void;
    children: Snippet;
  }

  let { title, action, busy, disabled, changed, onsave, onclose, children }: Props = $props();
  const id = $props.id();

  async function leave() {
    if (changed) {
      const question = {
        title: 'Discard changes?',
        body: "They aren't saved.",
        options: [{ id: 'discard', label: 'Discard changes' }],
      };
      if (!(await questions.ask(question))) return;
    }
    onclose();
  }

  // The page behind it changed, such as with Back.
  let visit = router.visits;
  $effect(() => {
    if (router.visits === visit) return;
    visit = router.visits;
    untrack(leave);
  });

  function submit(event: SubmitEvent) {
    event.preventDefault();
    if (!busy && !disabled) onsave();
  }
</script>

<!-- Another Back can leave the app. -->
<svelte:window onbeforeunload={(event) => changed && event.preventDefault()} />

<Modal label={title} onclose={leave} class="editor">
  <!-- svelte-ignore a11y_autofocus (a field would open the keyboard of a phone) -->
  <h2 tabindex="-1" autofocus>{title}</h2>
  <form {id} onsubmit={submit} novalidate>{@render children()}</form>
  <div class="actions">
    <Button variant="plain" onclick={onclose}>Cancel</Button>
    <Button variant="primary" type="submit" form={id} {busy} {disabled}>{action}</Button>
  </div>
  <ToastList {toasts} />
</Modal>

<style>
  :global(dialog.editor) {
    width: calc(100% - 32px);
    max-width: 520px;
    max-height: calc(100dvh - 32px);
    border: 1px solid var(--line);
    border-radius: var(--radius-l);
    --primary: var(--accent);
    --on-primary: var(--on-accent);
  }

  h2 {
    padding: 20px 20px 12px;
    font-size: 24px;
  }

  h2:focus {
    outline: none;
  }

  form {
    flex: 1 1 auto;
    display: flex;
    flex-direction: column;
    gap: 18px;
    min-height: 0;
    padding: 4px 20px 20px;
    overflow-y: auto;
  }

  form > :global(*) {
    flex: none;
  }

  .actions {
    display: flex;
    gap: 8px;
    padding: 12px 20px calc(16px + env(safe-area-inset-bottom));
    border-top: 1px solid color-mix(in srgb, var(--line) 40%, transparent);
  }

  .actions :global(.button) {
    flex: 1;
    min-height: 48px;
    border-radius: 24px;
  }

  @media (max-width: 599px) {
    :global(dialog.editor) {
      width: 100%;
      height: 100dvh;
      max-height: none;
      margin: 0;
      border: 0;
      border-radius: 0;
    }

    :global(dialog.editor > .content) {
      height: 100%;
    }

    h2 {
      padding-top: calc(20px + env(safe-area-inset-top));
    }
  }
</style>
