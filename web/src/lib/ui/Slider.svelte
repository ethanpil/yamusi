<script lang="ts">
  import { onDestroy } from 'svelte';

  interface Props {
    label: string;
    value: number;
    min?: number;
    max?: number;
    step?: number;
    disabled?: boolean;
    /** What to read aloud instead of the number, such as "1 minute 20 seconds". */
    valueText?: string;
    /** Runs for every movement. */
    oninput?: (value: number) => void;
    /** Runs once, when the person lets go. */
    onchange?: (value: number) => void;
  }

  let {
    label,
    value,
    min = 0,
    max = 100,
    step = 1,
    disabled = false,
    valueText,
    oninput,
    onchange,
  }: Props = $props();

  // Live updates arrive late and in small steps. Following them during a drag, or right after it,
  // would pull the handle away from the finger. So the person's value wins until things settle.
  const settleMs = 1500;
  let held = $state<number | null>(null);
  let release: ReturnType<typeof setTimeout> | undefined;
  onDestroy(() => clearTimeout(release));

  function move(event: Event & { currentTarget: HTMLInputElement }) {
    clearTimeout(release);
    held = event.currentTarget.valueAsNumber;
    oninput?.(held);
  }

  function drop(event: Event & { currentTarget: HTMLInputElement }) {
    clearTimeout(release);
    release = setTimeout(() => (held = null), settleMs);
    onchange?.(event.currentTarget.valueAsNumber);
  }
</script>

<input
  type="range"
  aria-label={label}
  aria-valuetext={valueText}
  {min}
  {max}
  {step}
  {disabled}
  value={held ?? value}
  oninput={move}
  onchange={drop}
/>

<style>
  input {
    flex: 1;
    min-width: 0;
    width: 100%;
    height: 28px;
    margin: 0;
    accent-color: var(--slider, var(--accent));
  }
</style>
