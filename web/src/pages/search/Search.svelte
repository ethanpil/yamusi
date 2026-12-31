<script lang="ts">
  // The results fill the page while people type. The field is above every page, and on phones on this one.
  import { onMount, tick, untrack } from 'svelte';
  import { MediaQuery } from 'svelte/reactivity';
  import { api, call } from '$lib/api/client';
  import { house } from '$lib/house.svelte';
  import { live } from '$lib/live.svelte';
  import { resource } from '$lib/resource.svelte';
  import { router } from '$lib/router.svelte';
  import Button from '$lib/ui/Button.svelte';
  import EmptyState from '$lib/ui/EmptyState.svelte';
  import Waiting from '$lib/ui/Waiting.svelte';
  import { contentTopics } from '../automation/kinds';
  import { finder } from './finder.svelte';
  import Results from './Results.svelte';
  import { countIn, scopeNames, scopes } from './scopes';
  import SearchBar from './SearchBar.svelte';
  import { searching } from './searching.svelte';

  // Keep in step with Shell, which has the field above the page.
  const wide = new MediaQuery('min-width: 1000px');
  const { text, scope } = $derived(searching);
  const { result, problem } = $derived(finder);
  const settings = resource(() => call(api.GET('/api/v1/settings')), ['settings']);

  const filled = $derived(result ? scopes.filter((one) => countIn(result, one)) : []);
  /** Whether "No matches" is true for the words in the field. */
  const certain = $derived(finder.covers(text));
  const nothing = $derived(certain && !filled.length);
  /** The scope has nothing, but others do. Then those are on the screen at once. */
  const elsewhere = $derived(filled.length > 0 && scope !== 'everything' && !filled.includes(scope));
  const shown = $derived(scope === 'everything' || elsewhere ? filled : [scope]);
  const others = $derived(filled.filter((one) => !shown.includes(one)));
  const online = $derived(settings.data?.radioSearch === true && (scope === 'radio' || nothing));

  /** For screen readers, which don't see that the page changed. */
  const matches = $derived(result && filled.length ? countIn(result, ...shown) : '');
  const all = $derived(!!finder.expanded && finder.expanded === text.trim());
  /** The list that people asked to see more of, or empty for the rest. */
  let loading = $state<string>();
  let results = $state<HTMLElement>();
  let status = $state<HTMLElement>();

  $effect(() => finder.find(text));
  $effect(() => live.onChanged(['favorites', 'schedules', ...contentTopics], () => void finder.load()));

  /** The server doesn't announce a change of these, but they are in the state. */
  const inputs = $derived(
    JSON.stringify(
      house.receivers.map(({ name, online, zones }) => [name, online, zones.map((zone) => [zone.music, zone.inputs])]),
    ),
  );
  let known = '';
  $effect(() => {
    if (!house.loaded || inputs === known) return;
    if (known) void finder.load();
    known = inputs;
  });

  // Other results start at the top. Those that people come back to stay where they were.
  const wanted = $derived(`${scope} ${text}`);
  let before = untrack(() => wanted);
  $effect(() => {
    const page = results?.closest('main');
    if (page && wanted !== before) page.scrollTop = 0;
    before = wanted;
  });

  // What has the focus can be gone with the next answer. Then keyboards go on from the page.
  let focused = false;
  const watched = () => [result, problem, scope];
  $effect.pre(() => {
    watched();
    focused = !!status?.closest('main')?.contains(document.activeElement);
  });
  $effect(() => {
    watched();
    if (focused && document.activeElement === document.body) {
      status?.closest('main')?.focus({ preventScroll: true });
    }
  });

  onMount(() => {
    // After the frame has moved the focus to the new page. Back shows the results instead, which
    // the keyboard of a phone would hide.
    const frame = requestAnimationFrame(() => {
      if (!untrack(() => text)) searching.field?.focus();
    });
    return () => {
      cancelAnimationFrame(frame);
      finder.leave();
    };
  });

  /** Shows more, and goes on with the first new one in the list. */
  async function expand(list = '') {
    const inList = () => hits(list ? `[data-list="${list}"] li` : 'li');
    const old = new Set(inList());
    const wanted = text;
    loading = list;
    await finder.more(list);
    loading = undefined;
    if (wanted !== text) return;
    await tick();
    inList().find((hit) => !old.has(hit))?.focus();
  }

  /** The main button or link of each result. */
  function hits(rows = 'li'): HTMLElement[] {
    const items = results?.querySelectorAll<HTMLElement>(rows) ?? [];
    return [...items].flatMap((li) => li.querySelector<HTMLElement>('a, button:enabled') ?? []);
  }

  const steps: Record<string, number> = { ArrowDown: 1, ArrowRight: 1, ArrowUp: -1, ArrowLeft: -1 };

  function resultKey(event: KeyboardEvent) {
    if (event.defaultPrevented) return; // A menu used the key.
    if (event.altKey || event.ctrlKey || event.metaKey) return; // Such as Back.
    const step = steps[event.key];
    if (event.key === 'Escape') {
      event.preventDefault();
      searching.field?.focus();
    } else if (step) {
      const all = hits();
      const at = all.findIndex((hit) => hit.closest('li')?.contains(event.target as Node));
      if (at < 0) return;
      event.preventDefault();
      if (at + step < 0) searching.field?.focus();
      else all[at + step]?.focus();
    }
  }
</script>

<svelte:head><title>Search · Yamusi</title></svelte:head>
<h1 class="visually-hidden">Search</h1>
{#if !wide.current}<SearchBar />{/if}

{#snippet findOnline()}
  <Button onclick={() => router.go(`/radio/search?q=${encodeURIComponent(text)}`)}>Find stations online</Button>
{/snippet}

<div role="status" bind:this={status}>
  {#if problem}
    <EmptyState text={problem}><Button onclick={finder.load}>Try again</Button></EmptyState>
  {:else if nothing}
    <EmptyState text="No matches">{#if online}{@render findOnline()}{/if}</EmptyState>
  {:else if elsewhere}
    <div class="instead">
      <!-- Only the sentence goes, so that the results below don't move. -->
      <p>{#if certain}<strong>No matches in {scopeNames[scope]}.</strong> Found elsewhere:{/if}</p>
      {#if online}{@render findOnline()}{/if}
    </div>
  {:else if matches}
    <p class="visually-hidden">{matches} {matches === '1' ? 'match' : 'matches'}</p>
  {/if}
</div>
{#if !result && !problem && text.trim()}<Waiting />{/if}

{#if result && filled.length}
  <!-- svelte-ignore a11y_no_static_element_interactions (only moves between the links in it) -->
  <div id="found" bind:this={results} onkeydown={resultKey}>
    <Results {result} {shown} {elsewhere} {all} open={all ? finder.open : []} {loading} onexpand={expand} />
    {#if scope === 'radio' && online && !elsewhere}<p class="online">{@render findOnline()}</p>{/if}
    {#if others.length}
      <h2 id="more">More results</h2>
      <ul class="others" aria-labelledby="more">
        {#each others as one (one)}
          <li>
            <Button onclick={() => searching.choose(one)}
              >{scopeNames[one]} <span class="count">{countIn(result, one)}</span></Button
            >
          </li>
        {/each}
        <li><Button variant="outline" onclick={() => searching.choose('everything')}>Search everything</Button></li>
      </ul>
    {/if}
  </div>
{/if}

<style>
  .instead {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 8px 16px;
    min-height: var(--tap);
    margin-bottom: 8px;
  }

  .instead p {
    color: var(--muted);
  }

  .instead strong {
    color: var(--text);
    font-weight: var(--bold);
  }

  .online {
    margin: 20px 0 14px;
  }

  h2 {
    display: flex;
    align-items: center;
    min-height: var(--tap);
    margin-bottom: 6px;
  }

  .others {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    margin: 0;
    padding: 0;
    list-style: none;
  }

  .count {
    margin-left: 4px;
    font-weight: 400;
    font-variant-numeric: tabular-nums;
  }
</style>
