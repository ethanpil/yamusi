<script lang="ts" module>
  export interface MenuItem {
    label: string;
    run: () => void;
    disabled?: boolean;
    danger?: boolean;
  }
</script>

<script lang="ts">
  import { tick } from 'svelte';
  import { glyphs } from './glyphs';
  import IconButton from './IconButton.svelte';

  interface Props {
    /** Names the button and the menu, such as "More for Paper Moons". */
    label: string;
    items: MenuItem[];
    icon?: string;
  }

  let { label, items, icon = glyphs.more }: Props = $props();

  const gap = 4;
  let open = $state(false);
  let button = $state<HTMLButtonElement>();
  let list = $state<HTMLDivElement>();
  const id = $props.id();

  async function show(focus: 'first' | 'last' = 'first') {
    open = true;
    await tick();
    place();
    options().at(focus === 'first' ? 0 : -1)?.focus();
  }

  function hide() {
    if (!open) return;
    open = false;
    button?.focus({ preventScroll: true });
  }

  /** Fixed, so a scrolling list can't clip it. Below the button if there's room, else above. */
  function place() {
    if (!button || !list) return;
    const at = button.getBoundingClientRect();
    const { offsetWidth: width, offsetHeight: height } = list;
    const below = at.bottom + gap;
    const top = below + height <= innerHeight ? below : at.top - gap - height;
    const left = Math.min(at.right - width, innerWidth - width - gap);
    list.style.top = `${Math.max(gap, top)}px`;
    list.style.left = `${Math.max(gap, left)}px`;
  }

  function options(): HTMLButtonElement[] {
    return [...(list?.querySelectorAll<HTMLButtonElement>('[role=menuitem]:enabled') ?? [])];
  }

  function buttonKey(event: KeyboardEvent) {
    if (event.key !== 'ArrowDown' && event.key !== 'ArrowUp') return;
    event.preventDefault();
    void show(event.key === 'ArrowDown' ? 'first' : 'last');
  }

  function menuKey(event: KeyboardEvent) {
    const all = options();
    const at = all.indexOf(document.activeElement as HTMLButtonElement);
    const goals: Record<string, number> = {
      ArrowDown: (at + 1) % all.length,
      ArrowUp: (at - 1 + all.length) % all.length,
      Home: 0,
      End: all.length - 1,
    };
    const goal = goals[event.key];
    if (goal !== undefined) {
      event.preventDefault();
      all[goal]?.focus();
    } else if (event.key === 'Escape') {
      event.preventDefault();
      event.stopPropagation(); // Closes the menu, not the dialog around it.
      hide();
    } else if (event.key === 'Tab') {
      hide(); // Then Tab moves on from the button.
    }
  }

  function choose(item: MenuItem) {
    hide();
    item.run();
  }

  /** The menu doesn't follow its button, so it closes when the page scrolls, but not when it does. */
  function scrolled(event: Event) {
    if (!list?.contains(event.target as Node)) hide();
  }
</script>

<svelte:window
  onscrollcapture={open ? scrolled : undefined}
  onresize={open ? hide : undefined}
/>

<IconButton
  {label}
  {icon}
  bind:element={button}
  aria-haspopup="menu"
  aria-expanded={open}
  aria-controls={open ? id : undefined}
  onclick={() => (open ? hide() : show())}
  onkeydown={buttonKey}
/>
{#if open}
  <!-- Catches presses outside the menu, so that closing it doesn't press what is behind it. -->
  <div class="shade" role="presentation" onclick={hide}></div>
  <div {id} class="menu" role="menu" tabindex="-1" aria-label={label} bind:this={list} onkeydown={menuKey}>
    {#each items as item (item.label)}
      <button
        type="button"
        role="menuitem"
        tabindex="-1"
        class={{ danger: item.danger }}
        disabled={item.disabled}
        onclick={() => choose(item)}>{item.label}</button
      >
    {/each}
  </div>
{/if}

<style>
  .shade {
    position: fixed;
    inset: 0;
    z-index: 20;
  }

  .menu {
    position: fixed;
    z-index: 20;
    display: flex;
    flex-direction: column;
    min-width: 200px;
    max-width: calc(100vw - 8px);
    max-height: calc(100dvh - 8px);
    padding: 6px;
    overflow-y: auto;
    border: 1px solid var(--line);
    border-radius: var(--radius);
    color: var(--text);
    background: var(--card);
    box-shadow: 0 8px 28px rgb(0 0 0 / 0.35);
    --focus: var(--text);
  }

  .menu button {
    flex: none;
    min-height: var(--tap);
    padding: 0 12px;
    border: 0;
    border-radius: var(--radius-s);
    background: none;
    text-align: left;
    font-weight: 600;
  }

  .menu button:hover:enabled,
  .menu button:focus-visible {
    background: var(--raised);
    outline-offset: -3px;
  }

  .menu button:disabled {
    opacity: 0.5;
  }

  .menu .danger {
    color: var(--danger);
  }
</style>
