<script lang="ts" module>
  export interface NavItem {
    label: string;
    href: string;
  }

  /** What the player bar needs to know about the layout. */
  export interface PlayerSlot {
    /** True on phones, where the zones are in a sheet instead of beside the page. */
    compact: boolean;
    openZones: () => void;
  }
</script>

<script lang="ts">
  import type { Snippet } from 'svelte';
  import { MediaQuery } from 'svelte/reactivity';
  import type { LiveStatus } from '$lib/live.svelte';
  import type { Toasts } from '$lib/toasts.svelte';
  import ConnectionBanner from './ConnectionBanner.svelte';
  import Sheet from './Sheet.svelte';
  import Toast from './Toast.svelte';

  interface Props {
    nav: NavItem[];
    path: string;
    connection: LiveStatus;
    toasts: Toasts;
    children: Snippet;
    zones?: Snippet;
    player?: Snippet<[PlayerSlot]>;
  }

  let { nav, path, connection, toasts, children, zones, player }: Props = $props();

  const zonesHint = 'Tap + to add zones';
  // Keep in step with the media queries below and in app.css.
  const wide = new MediaQuery('min-width: 1000px');
  let sheetOpen = $state(false);
  let main = $state<HTMLElement>();

  // The layout can grow while the sheet is open, such as when a tablet turns.
  const showSheet = $derived(sheetOpen && !wide.current);

  // A new page starts at the top, and keyboards and screen readers continue from there.
  let shownPath = '';
  $effect(() => {
    if (shownPath && shownPath !== path && main) {
      main.scrollTop = 0;
      main.focus({ preventScroll: true });
    }
    shownPath = path;
  });

  function isCurrent(href: string): boolean {
    return path === href || path.startsWith(`${href}/`);
  }
</script>

<div class="shell">
  <ConnectionBanner status={connection} />
  <div class="columns">
    <nav aria-label="Main">
      <p class="brand">yamusi</p>
      {#each nav as item (item.href)}
        <a href={item.href} aria-current={isCurrent(item.href) ? 'page' : undefined}>{item.label}</a>
      {/each}
    </nav>
    <main bind:this={main} tabindex="-1">{@render children()}</main>
    {#if zones && wide.current}
      <aside aria-label="Zones">
        <h2>Zones</h2>
        <p class="hint">{zonesHint}</p>
        {@render zones()}
      </aside>
    {/if}
  </div>
  <!-- Always here, because screen readers only announce changes inside a region they know. -->
  <div class="toasts" role="status">
    {#each toasts.items as toast (toast.id)}
      <Toast {toast} onclose={() => toasts.dismiss(toast.id)} />
    {/each}
  </div>
  {#if player}
    <section class="player" aria-label="Player">
      {@render player({ compact: !wide.current, openZones: () => (sheetOpen = true) })}
    </section>
  {/if}
</div>

{#if zones}
  <Sheet open={showSheet} title="Zones" hint={zonesHint} onclose={() => (sheetOpen = false)}>
    {@render zones()}
  </Sheet>
{/if}

<style>
  .shell {
    display: flex;
    flex-direction: column;
    height: 100dvh;
  }

  .columns {
    flex: 1;
    display: flex;
    min-height: 0;
  }

  nav {
    flex: none;
    display: flex;
    flex-direction: column;
    gap: 4px;
    width: 180px;
    padding: 22px 14px;
    overflow-y: auto;
  }

  .brand {
    margin: 0 0 14px 12px;
    font-size: 26px;
    font-weight: var(--heavy);
  }

  nav a {
    flex: none;
    display: flex;
    align-items: center;
    min-height: var(--tap);
    padding: 0 12px;
    border-radius: 10px;
    color: inherit;
    font-weight: var(--bold);
    text-decoration: none;
  }

  nav a:hover {
    background: var(--card);
  }

  nav a[aria-current] {
    background: var(--raised);
  }

  main {
    flex: 1;
    min-width: 0;
    padding: 24px 24px 32px;
    overflow-y: auto;
    background: var(--panel);
  }

  main:focus {
    outline: none;
  }

  aside {
    flex: none;
    width: 370px;
    padding: 24px 18px;
    overflow-y: auto;
  }

  .hint {
    margin: 2px 0 12px;
    font-size: var(--size-s);
    color: var(--muted);
  }

  .toasts,
  .player {
    flex: none;
  }

  .player {
    padding-bottom: env(safe-area-inset-bottom);
  }

  @media (max-width: 999px) {
    .columns {
      flex-direction: column;
    }

    nav {
      flex-direction: row;
      width: auto;
      padding: calc(12px + env(safe-area-inset-top)) 10px 12px;
      overflow-x: auto;
    }

    .brand {
      display: none;
    }

    nav a {
      border-radius: 22px;
      font-size: 15px;
    }

    main {
      padding: 20px 16px;
    }
  }
</style>
