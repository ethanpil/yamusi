<script lang="ts">
  // A text field with its label and what is wrong with it.
  import type { HTMLInputAttributes } from 'svelte/elements';

  interface Props extends HTMLInputAttributes {
    label: string;
    value: string;
    problem?: string;
    element?: HTMLInputElement;
  }

  let {
    label,
    value = $bindable(),
    problem = '',
    type = 'text',
    element = $bindable(),
    ...rest
  }: Props = $props();
  const id = $props.id();
</script>

<div class="field">
  <label for={id}>{label}</label>
  <input
    {id}
    {type}
    autocomplete="off"
    dir="auto"
    {...rest}
    aria-invalid={problem ? true : undefined}
    aria-describedby={`${id}-problem`}
    bind:value
    bind:this={element}
  />
  <p id={`${id}-problem`} role="alert">{problem}</p>
</div>

<style>
  .field {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }

  label {
    font-weight: var(--bold);
  }

  input {
    width: 100%;
    min-height: 48px;
    padding: 0 14px;
    border: 1.5px solid var(--line);
    border-radius: 12px;
    background: var(--panel);
    font-size: 17px;
  }

  p {
    color: var(--danger);
  }

  p:empty {
    display: none;
  }
</style>
