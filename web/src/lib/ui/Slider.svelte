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

  // Browsers send no change event when a drag ends where it began. So the end of a drag commits
  // too, a moment later, which leaves the change event time to come first with the final value.
  const changeMs = 50;
  let fallback: ReturnType<typeof setTimeout> | undefined;
  /** The value that this movement committed, so that nothing commits it twice. */
  let committed: number | null = null;
  /** The finger or mouse that drags the handle. */
  let pointer: number | null = null;

  onDestroy(() => {
    clearTimeout(release);
    if (fallback !== undefined && held !== null) commit(held);
  });

  function move(event: Event & { currentTarget: HTMLInputElement }) {
    clearTimeout(release);
    cancelFallback();
    committed = null;
    held = event.currentTarget.valueAsNumber;
    oninput?.(held);
  }

  function drop(event: Event & { currentTarget: HTMLInputElement }) {
    settle();
    commit(event.currentTarget.valueAsNumber);
  }

  /** The person let go, with or without a change event. */
  function end() {
    pointer = null;
    if (held === null) return;
    const value = held;
    settle();
    cancelFallback();
    fallback = setTimeout(() => commit(value), changeMs);
  }

  function lift(event: PointerEvent) {
    if (pointer === null || event.pointerId === pointer) end();
  }

  function settle() {
    clearTimeout(release);
    release = setTimeout(() => {
      held = null;
      committed = null;
    }, settleMs);
  }

  function commit(value: number) {
    cancelFallback();
    if (value === committed) return;
    committed = value;
    onchange?.(value);
  }

  function cancelFallback() {
    clearTimeout(fallback);
    fallback = undefined;
  }
</script>

<!-- On the window, because a drag can end outside of the slider. -->
<svelte:window onpointerupcapture={lift} onpointercancelcapture={lift} />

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
  onpointerdown={(event) => (pointer = event.pointerId)}
  onkeyup={() => pointer === null && end()}
  onblur={end}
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
