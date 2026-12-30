<script lang="ts">
  import type { Snippet } from 'svelte';
  import { glyphs } from './glyphs';
  import Icon from './Icon.svelte';
  import IconButton from './IconButton.svelte';

  interface Props {
    label: string;
    value: string;
    placeholder?: string;
    maxlength?: number;
    /** At the start of the field, such as a Menu that says where to search. */
    start?: Snippet;
    /** Runs for every key that changes the text. */
    onchange: (text: string) => void;
    onkeydown?: (event: KeyboardEvent) => void;
    element?: HTMLInputElement;
  }

  let {
    label,
    value,
    placeholder,
    start,
    maxlength = 200,
    onchange,
    onkeydown,
    element = $bindable(),
  }: Props = $props();

  function clear() {
    onchange('');
    element?.focus();
  }

  function key(event: KeyboardEvent) {
    if (event.isComposing) return; // The key belongs to an input method, such as for Japanese.
    if (event.key === 'Escape' && value) {
      event.preventDefault();
      clear();
    } else onkeydown?.(event);
  }
</script>

<div class={['field', { started: start }]} role="search">
  {@render start?.()}
  <Icon d={glyphs.search} size={22} stroke={2.2} />
  <input
    bind:this={element}
    type="text"
    dir="auto"
    inputmode="search"
    enterkeyhint="search"
    aria-label={label}
    {placeholder}
    {maxlength}
    autocomplete="off"
    autocapitalize="off"
    spellcheck="false"
    {value}
    oninput={(event) => onchange(event.currentTarget.value)}
    onkeydown={key}
  />
  {#if value}<IconButton label="Clear" icon={glyphs.close} size={18} onclick={clear} />{/if}
</div>

<style>
  .field {
    display: flex;
    align-items: center;
    gap: 10px;
    height: 52px;
    margin-bottom: var(--field-gap, 14px);
    padding: 0 4px 0 16px;
    border: 1.5px solid var(--line);
    border-radius: 26px;
    background: var(--card);
  }

  .started {
    padding-left: 0;
  }

  input::placeholder {
    color: var(--muted);
    opacity: 1;
  }

  .field:has(input:focus-visible) {
    outline: 3px solid var(--focus);
    outline-offset: 1px;
  }

  .field > :global(svg) {
    flex: none;
  }

  input {
    flex: 1;
    min-width: 0;
    height: 100%;
    padding: 0;
    border: 0;
    outline: none;
    background: none;
    font-size: 17px;
  }
</style>
