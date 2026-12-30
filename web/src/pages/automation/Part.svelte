<script lang="ts">
  // A part of a form: its label, something to set, and what is wrong with it.
  import type { Snippet } from 'svelte';

  interface Props {
    label: string;
    problem?: string;
    children: Snippet;
  }

  let { label, problem = '', children }: Props = $props();
  const id = $props.id();
  let part = $state<HTMLElement>();

  // It can be far from the button that found the problem.
  $effect(() => {
    if (!problem) return;
    const field = part?.querySelector<HTMLElement>('button, input, select');
    field?.focus({ preventScroll: true });
    part?.scrollIntoView({ block: 'nearest' });
  });
</script>

<div class="part" role="group" aria-labelledby={id} aria-describedby={`${id}-problem`} bind:this={part}>
  <span {id} class="label">{label}</span>
  {@render children()}
  <p id={`${id}-problem`} role="alert">{problem}</p>
</div>

<style>
  .part {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }

  .label {
    font-weight: var(--bold);
  }

  p {
    color: var(--danger);
  }

  p:empty {
    display: none;
  }
</style>
