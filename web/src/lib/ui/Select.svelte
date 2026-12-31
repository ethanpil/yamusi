<script lang="ts" generics="V extends string">
  // One of a few choices, with the label in front.
  import { glyphs } from './glyphs';
  import Icon from './Icon.svelte';

  interface Props {
    label: string;
    /** Hides the label, where the same words are already in front. */
    bare?: boolean;
    value: V;
    options: readonly { value: V; label: string }[];
    disabled?: boolean;
    onchange: (value: V) => unknown;
  }

  let { label, bare = false, value, options, disabled = false, onchange }: Props = $props();
  /** What the person chose, until the change is done. If it fails, the old value is back. */
  let chosen = $state<V | null>(null);

  async function change(next: V) {
    chosen = next;
    try {
      await onchange(next);
    } finally {
      if (chosen === next) chosen = null;
    }
  }
</script>

<label>
  <span class={{ 'visually-hidden': bare }}>{label}</span>
  <div>
    <select
      value={chosen ?? value}
      {disabled}
      onchange={(event) => change(event.currentTarget.value as V)}
    >
      {#each options as option (option.value)}
        <option value={option.value}>{option.label}</option>
      {/each}
    </select>
    <Icon d={glyphs.down} size={16} stroke={2.4} />
  </div>
</label>

<style>
  label {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0; /* Where there is little room, the choice ends in "…". */
  }

  span {
    flex: none;
    color: var(--muted);
    font-size: var(--size-s);
  }

  select {
    min-height: var(--tap);
    min-width: 0;
    max-width: 100%;
    text-overflow: ellipsis;
    padding: 0 38px 0 16px;
    border: 0;
    border-radius: 22px;
    background: var(--raised);
    font-weight: var(--bold);
    cursor: pointer;
    appearance: none;
  }

  select:disabled {
    opacity: 0.55;
  }

  div {
    position: relative;
    display: flex;
    align-items: center;
    min-width: 0;
  }

  div > :global(svg) {
    position: absolute;
    right: 14px;
    pointer-events: none;
  }

  option {
    background: var(--panel);
    color: var(--text);
  }
</style>
