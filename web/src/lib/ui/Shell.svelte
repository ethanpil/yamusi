<script lang="ts" module>
  export interface NavItem {
    label: string;
    href: string;
    /** Other addresses that belong to it, such as /albums for the library. */
    also?: string[];
    /** On phones, it's in the More menu, because there is room for few. */
    more?: boolean;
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
  import { router } from '$lib/router.svelte';
  import ConnectionBanner from './ConnectionBanner.svelte';
  import Menu from './Menu.svelte';
  import Sheet from './Sheet.svelte';
  import ToastList from './ToastList.svelte';

  interface Props {
    nav: NavItem[];
    path: string;
    connection: LiveStatus;
    toasts: Toasts;
    children: Snippet;
    zones?: Snippet;
    /** A line above the zones. */
    hint?: string;
    player?: Snippet<[PlayerSlot]>;
  }

  let { nav, path, connection, toasts, children, zones, hint, player }: Props = $props();

  // Keep in step with the media queries below and in app.css.
  const wide = new MediaQuery('min-width: 1000px');
  /** When the zones were opened. Going to a page closes them, because they would cover it. */
  let sheetVisit = $state<number | null>(null);
  let main = $state<HTMLElement>();

  const links = $derived(nav.filter((item) => wide.current || !item.more));
  const more = $derived(nav.filter((item) => !wide.current && item.more));

  // The layout can grow while the sheet is open, such as when a tablet turns.
  const showSheet = $derived(sheetVisit === router.visits && !wide.current);

  // A new page starts at the top, and Back returns to where the person was. Keyboards and screen
  // readers continue from there.
  let shownPath = '';
  $effect(() => {
    if (shownPath && shownPath !== path && main) {
      scrollTo(main, router.scrolled);
      main.focus({ preventScroll: true });
    } else if (!shownPath && main && router.scrolled) {
      scrollTo(main, router.scrolled); // After a reload or a new sign-in.
    }
    shownPath = path;
  });

  /** Lists get their full height a moment after they open, so this tries until it fits. */
  const patienceMs = 1500;
  let trying = 0;

  function scrollTo(page: HTMLElement, top: number) {
    const until = performance.now() + patienceMs;
    cancelAnimationFrame(trying);
    const attempt = () => {
      page.scrollTop = top;
      if (Math.abs(page.scrollTop - top) > 1 && performance.now() < until) {
        trying = requestAnimationFrame(attempt);
      }
    };
    attempt();
  }

  function isCurrent({ href, also = [] }: NavItem): boolean {
    if (href === '/') return path === '/';
    return [href, ...also].some((start) => path === start || path.startsWith(`${start}/`));
  }
</script>

<div class="shell">
  <ConnectionBanner status={connection} />
  <div class="columns">
    <nav aria-label="Main">
      <p class="brand">yamusi</p>
      {#each links as item (item.href)}
        <a href={item.href} aria-current={isCurrent(item) ? 'page' : undefined}>{item.label}</a>
      {/each}
      {#if more.length}
        <span class={['more', { current: more.some(isCurrent) }]}>
          <Menu
            label="More pages"
            items={more.map(({ label, href }) => ({ label, run: () => router.go(href) }))}
          />
        </span>
      {/if}
    </nav>
    <main
      bind:this={main}
      tabindex="-1"
      onscroll={(event) => (router.scrolled = event.currentTarget.scrollTop)}
      onwheel={() => cancelAnimationFrame(trying)}
      ontouchmove={() => cancelAnimationFrame(trying)}
    >{@render children()}</main>
    {#if zones && wide.current}
      <aside aria-label="Zones">
        <h2>Zones</h2>
        {#if hint}<p class="hint">{hint}</p>{/if}
        {@render zones()}
      </aside>
    {/if}
  </div>
  <ToastList {toasts} />
  {#if player}
    <section class="player" aria-label="Player">
      {@render player({ compact: !wide.current, openZones: () => (sheetVisit = router.visits) })}
    </section>
  {/if}
</div>

{#if zones}
  <Sheet open={showSheet} title="Zones" tall {hint} onclose={() => (sheetVisit = null)}>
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

  @media (hover: hover) {
    nav a:hover {
      background: var(--card);
    }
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

  h2 {
    margin-bottom: 12px;
  }

  .hint {
    margin: -10px 0 12px;
    font-size: var(--size-s);
    color: var(--muted);
  }

  .player {
    flex: none;
    padding-bottom: env(safe-area-inset-bottom);
  }

  @media (max-width: 999px) {
    .columns {
      flex-direction: column;
    }

    nav {
      flex-direction: row;
      width: auto;
      padding: calc(12px + env(safe-area-inset-top)) 10px 0;
      overflow-x: auto;
      background: var(--panel);
    }

    .brand {
      display: none;
    }

    nav a {
      flex: 1 1 auto;
      justify-content: center;
      padding: 0 8px;
      border-radius: 22px;
      font-size: 15px;
    }

    .more {
      display: flex;
      border-radius: 50%;
    }

    .current {
      background: var(--raised);
    }

    main {
      padding: 20px 16px;
    }
  }
</style>
