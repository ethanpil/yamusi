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
  /** Where the handle is, from 0 to 1. The browser puts it at whole steps. */
  const part = $derived.by(() => {
    if (max <= min) return 0;
    const steps = Math.round(((held ?? value) - min) / step);
    return Math.min(Math.max((steps * step) / (max - min), 0), 1);
  });
  let release: ReturnType<typeof setTimeout> | undefined;

  // Browsers send no change event when a drag ends where it began. So the end of a drag commits
  // too, a moment later, which leaves the change event time to come first with the final value.
  const changeMs = 50;
  let fallback: ReturnType<typeof setTimeout> | undefined;
  /** The value that this movement committed, so that nothing commits it twice. */
  let committed: number | null = null;
  /** The finger or mouse that drags the handle. */
  let pointer: number | null = null;

  // A slider jumps to the finger as soon as it is touched, also when the person only wants to scroll
  // the list. So a touch counts once it moves sideways or ends. If it turns into a scroll, the
  // browser cancels it.
  const sidewaysPx = 8;
  /** Where a finger came down that may still want to scroll. */
  let touch: { x: number; y: number } | null = null;
  let scrolled = false;

  onDestroy(() => {
    clearTimeout(release);
    if (fallback !== undefined && held !== null) commit(held);
  });

  function down(event: PointerEvent) {
    pointer = event.pointerId;
    touch = event.pointerType === 'touch' ? { x: event.clientX, y: event.clientY } : null;
    scrolled = false;
  }

  function slide(event: PointerEvent) {
    if (!touch || event.pointerId !== pointer) return;
    const x = Math.abs(event.clientX - touch.x);
    if (x < sidewaysPx || x < Math.abs(event.clientY - touch.y)) return;
    touch = null;
    if (held !== null) oninput?.(held);
  }

  function cancel(event: PointerEvent) {
    if (!touch) return lift(event);
    if (event.pointerId !== pointer) return;
    pointer = touch = held = null;
    scrolled = true;
  }

  function move(event: Event & { currentTarget: HTMLInputElement }) {
    if (scrolled) return;
    clearTimeout(release);
    cancelFallback();
    committed = null;
    held = event.currentTarget.valueAsNumber;
    if (!touch) oninput?.(held);
  }

  function drop(event: Event & { currentTarget: HTMLInputElement }) {
    if (scrolled) {
      event.currentTarget.valueAsNumber = value;
      return;
    }
    settle();
    commit(event.currentTarget.valueAsNumber);
  }

  /** The person let go, with or without a change event. */
  function end() {
    pointer = touch = null;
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
<svelte:window onpointerupcapture={lift} onpointercancelcapture={cancel} />

<input
  type="range"
  aria-label={label}
  aria-valuetext={valueText}
  {min}
  {max}
  {step}
  {disabled}
  value={held ?? value}
  style:--part={part}
  oninput={move}
  onchange={drop}
  onpointerdown={down}
  onpointermove={slide}
  onkeydown={() => (scrolled = false)}
  onkeyup={() => pointer === null && end()}
  onblur={end}
/>

<style>
  input {
    flex: 1;
    min-width: 0;
    width: 100%;
    height: var(--tap);
    margin: 0;
    background: none;
    cursor: pointer;
    appearance: none;
    touch-action: pan-y;
    --fill: var(--slider, var(--accent-text));
    /* Where the middle of the handle is. */
    --at: calc(9px + var(--part) * (100% - 18px));
    --bar: linear-gradient(
      to right,
      var(--fill) var(--at),
      var(--rail, color-mix(in srgb, var(--line) 55%, transparent)) var(--at)
    );
  }

  input:disabled {
    cursor: not-allowed;
    opacity: 0.45;
  }

  /* Browsers drop a rule with a selector that they don't know, so each has its own. */
  input::-webkit-slider-runnable-track {
    height: 6px;
    border-radius: 3px;
    background: var(--bar);
  }

  input::-moz-range-track {
    height: 6px;
    border-radius: 3px;
    background: var(--bar);
  }

  input::-webkit-slider-thumb {
    width: 18px;
    height: 18px;
    margin-top: -6px;
    border: 0;
    border-radius: 50%;
    background: var(--fill);
    appearance: none;
  }

  input::-moz-range-thumb {
    width: 18px;
    height: 18px;
    border: 0;
    border-radius: 50%;
    background: var(--fill);
  }

  /* Forced colors remove the backgrounds, so the browser draws the slider. */
  @media (forced-colors: active) {
    input,
    input::-webkit-slider-runnable-track,
    input::-webkit-slider-thumb {
      appearance: auto;
    }
  }
</style>
