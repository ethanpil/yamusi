<script lang="ts">
  import type { Questions } from '$lib/questions.svelte';
  import Button from './Button.svelte';
  import Dialog from './Dialog.svelte';

  let { questions }: { questions: Questions } = $props();
  const question = $derived(questions.current);
</script>

{#snippet body()}<p>{question?.body}</p>{/snippet}

{#if question}
  <!-- Keyed, so a second question opens a new dialog and moves the focus to it. -->
  {#key question}
    <Dialog open title={question.title} onclose={() => questions.answer(null)} children={question.body ? body : undefined}>
      {#snippet actions()}
        {#each question.options as option (option.id)}
          <Button variant="primary" onclick={() => questions.answer(option.id)}>
            {option.label}
          </Button>
        {/each}
        <Button variant="plain" onclick={() => questions.answer(null)}>Cancel</Button>
      {/snippet}
    </Dialog>
  {/key}
{/if}

<style>
  p {
    overflow-wrap: anywhere;
  }
</style>
