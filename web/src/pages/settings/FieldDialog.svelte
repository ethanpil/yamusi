<script lang="ts">
  // Asks for one line of text, such as a name.
  import type { HTMLInputAttributes } from 'svelte/elements';
  import { mounted } from '$lib/mounted';
  import Button from '$lib/ui/Button.svelte';
  import Dialog from '$lib/ui/Dialog.svelte';
  import Field from './Field.svelte';

  interface Props {
    title: string;
    label: string;
    value?: string;
    /** The button, such as "Add receiver". */
    action: string;
    /** What to say if the field is empty. Leave it out if that is fine. */
    required?: string;
    /** More for the field, such as maxlength. */
    input?: HTMLInputAttributes;
    /** The dialog closes afterward, unless it throws. Then it shows why. */
    onsave: (value: string) => Promise<unknown>;
    onclose: () => void;
  }

  let { title, label, value = '', action, required, input, onsave, onclose }: Props = $props();
  const id = $props.id();
  const here = mounted();
  // svelte-ignore state_referenced_locally (the field starts from it)
  let text = $state(value);
  let problem = $state('');
  let busy = $state(false);
  let field = $state<HTMLInputElement>();

  async function save(event: SubmitEvent) {
    event.preventDefault();
    if (busy) return;
    if (required && !text.trim()) {
      problem = required;
      field?.focus();
      return;
    }
    busy = true;
    problem = '';
    try {
      await onsave(text.trim());
      if (here()) onclose();
    } catch (error) {
      problem = (error as Error).message;
      field?.focus();
    } finally {
      busy = false;
    }
  }
</script>

<Dialog open {title} {onclose}>
  <form {id} onsubmit={save} novalidate>
    <Field
      {...input}
      {label}
      {problem}
      bind:value={text}
      bind:element={field}
      oninput={() => (problem = '')}
    />
  </form>
  {#snippet actions()}
    <Button variant="primary" type="submit" form={id} {busy}>{action}</Button>
    <Button variant="plain" onclick={onclose}>Cancel</Button>
  {/snippet}
</Dialog>
