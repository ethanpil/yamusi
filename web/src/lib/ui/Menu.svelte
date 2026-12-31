<script lang="ts" module>
  export interface MenuItem {
    label: string;
    run: () => void;
    /** Makes it one of several to choose from, with a check mark for the current one. */
    checked?: boolean;
    /** A short fact at the end, such as a number. */
    detail?: string;
    disabled?: boolean;
    danger?: boolean;
  }
</script>

<script lang="ts">
  import { tick } from 'svelte';
  import { glyphs } from './glyphs';
  import Icon from './Icon.svelte';
  import IconButton from './IconButton.svelte';

  interface Props {
    /** Names the button and the menu, such as "More for Paper Moons". */
    label: string;
    /**
     * While the menu is open, it keeps those that it opened with, because the row around it can get
     * another song. So run must hold what it works on, and not read a prop when it's called.
     */
    items: MenuItem[];
    icon?: string;
    /** Shows this and an arrow instead of the icon. */
    text?: string;
    /** Narrower, for rows where the text needs the room. */
    slim?: boolean;
  }

  let { label, items, icon = glyphs.more, text, slim = false }: Props = $props();

  const gap = 4;
  let opened = $state.raw<{ label: string; items: MenuItem[] } | null>(null);
  const open = $derived(opened !== null);
  let button = $state<HTMLButtonElement>();
  let layer = $state<HTMLDivElement>();
  let list = $state<HTMLDivElement>();
  const id = $props.id();

  async function show(focus: 'first' | 'last' = 'first') {
    opened = { label, items };
    await tick();
    layer?.showPopover?.(); // Browsers without it show it anyway.
    place();
    const all = options();
    const checked = all.find((option) => option.ariaChecked === 'true');
    (checked ?? all.at(focus === 'first' ? 0 : -1))?.focus();
  }

  function hide() {
    if (!open) return;
    opened = null;
    button?.focus({ preventScroll: true });
  }

  /** In the browser's top layer, so that no list around it clips or moves it. Below the button if there's room, else above. */
  function place() {
    if (!button || !list) return;
    const at = button.getBoundingClientRect();
    const { offsetWidth: width, offsetHeight: height } = list;
    const edge = button.parentElement?.clientLeft ?? 0; // The border of the field around a text button.
    const below = at.bottom + gap;
    const top = below + height <= innerHeight ? below : at.top - gap - height;
    const left = Math.min(text ? at.left - edge : at.right - width, innerWidth - width - gap);
    list.style.top = `${Math.max(gap, top)}px`;
    list.style.left = `${Math.max(gap, left)}px`;
  }

  function options(): HTMLButtonElement[] {
    return [...(list?.querySelectorAll<HTMLButtonElement>('button:enabled') ?? [])];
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

{#if text}
  <button
    type="button"
    class="named"
    aria-label={`${label}: ${text}`}
    bind:this={button}
    aria-haspopup="menu"
    aria-expanded={open}
    aria-controls={open ? id : undefined}
    onclick={() => (open ? hide() : show())}
    onkeydown={buttonKey}>{text}<Icon d={glyphs.down} size={16} stroke={2.4} /></button
  >
{:else}
  <IconButton
    {label}
    {icon}
    class={slim ? 'slim' : undefined}
    bind:element={button}
    aria-haspopup="menu"
    aria-expanded={open}
    aria-controls={open ? id : undefined}
    onclick={() => (open ? hide() : show())}
    onkeydown={buttonKey}
  />
{/if}
{#if opened}
  <!-- The layer catches presses outside the menu, so that they don't press what is behind it. -->
  <div
    bind:this={layer}
    popover="manual"
    class="layer"
    role="presentation"
    onclick={(event) => event.target === layer && hide()}
  >
    <div {id} class="menu" role="menu" tabindex="-1" aria-label={opened.label} bind:this={list} onkeydown={menuKey}>
      {#each opened.items as item (item.label)}
        <button
          type="button"
          role={item.checked === undefined ? 'menuitem' : 'menuitemradio'}
          aria-checked={item.checked}
          tabindex="-1"
          class={{ danger: item.danger }}
          disabled={item.disabled}
          onclick={() => choose(item)}
          >{#if item.checked !== undefined}<span class="mark"
              >{#if item.checked}<Icon d={glyphs.check} size={18} stroke={2.4} />{/if}</span
            >{/if}<span class="label">{item.label}</span>{#if item.detail}<span class="detail">{item.detail}</span
            >{/if}</button
        >
      {/each}
    </div>
  </div>
{/if}

<style>
  :global(button.icon-button.slim) {
    position: relative;
    width: 30px;
    border-radius: 15px;
  }

  /* Fingers can hit it as easily as others. */
  :global(button.icon-button.slim)::after {
    content: '';
    position: absolute;
    inset: 0 -2px 0 -12px;
  }

  .named {
    flex: none;
    display: flex;
    align-items: center;
    gap: 8px;
    align-self: stretch;
    padding: 0 14px 0 18px;
    border: 0;
    border-radius: 26px 0 0 26px;
    background: var(--raised);
    font-size: 15px;
    font-weight: var(--bold);
  }

  /* As wide as for its longest text, so that what follows doesn't move when the text changes. */
  @media (min-width: 1000px) {
    .named {
      justify-content: space-between;
      min-width: 170px;
    }
  }

  .mark {
    flex: none;
    display: flex;
    width: 18px;
  }

  .label {
    flex: 1;
  }

  .detail {
    margin-left: 16px;
    color: var(--muted);
    font-size: var(--size-s);
    font-variant-numeric: tabular-nums;
  }

  .layer {
    position: fixed;
    inset: 0;
    width: auto;
    height: auto;
    margin: 0;
    padding: 0;
    overflow: hidden;
    border: 0;
    background: none;
  }

  .menu {
    position: fixed;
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
    display: flex;
    align-items: center;
    gap: 10px;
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
