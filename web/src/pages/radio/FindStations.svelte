<script lang="ts">
  // Searches Radio Browser. The address holds the search, so that Back returns to it.
  import { onMount } from 'svelte';
  import { api, call } from '$lib/api/client';
  import { resource } from '$lib/resource.svelte';
  import { router } from '$lib/router.svelte';
  import Button from '$lib/ui/Button.svelte';
  import EmptyState from '$lib/ui/EmptyState.svelte';
  import SearchField from '$lib/ui/SearchField.svelte';
  import Select from '$lib/ui/Select.svelte';
  import Waiting from '$lib/ui/Waiting.svelte';
  import { countryName } from './countries';
  import { StationFinder } from './finder.svelte';
  import FoundRow from './FoundRow.svelte';
  import RadioTabs from './RadioTabs.svelte';

  const finder = new StationFinder();
  const settings = resource(() => call(api.GET('/api/v1/settings')), ['settings']);
  const saved = resource(() => call(api.GET('/api/v1/stations')), ['stations']);
  const off = $derived(settings.data?.radioSearch === false);
  const on = $derived(settings.data?.radioSearch === true);

  const read = (name: string, max: number) => (router.query.get(name) ?? '').slice(0, max);
  const q = $derived(read('q', 200));
  const country = $derived(read('country', 2));
  const tag = $derived(read('tag', 100));

  const countries = resource(async () => (on ? call(api.GET('/api/v1/stations/countries')) : null), []);
  const genres = resource(
    async () =>
      on ? call(api.GET('/api/v1/stations/tags', { params: { query: { limit: 200 } } })) : null,
    [],
  );
  const countryChoices = $derived(
    choices(countries.data?.items.map(({ code, name }) => ({ value: code, label: countryName(code) || name })), country),
  );
  const genreChoices = $derived(
    choices(genres.data?.items.map(({ name }) => ({ value: name, label: name })), tag),
  );

  $effect(() => {
    if (on) finder.find({ q, country, tag });
  });
  onMount(() => () => finder.leave());

  /** What a search result is saved as. The list of saved stations is newer than the result. */
  const savedAs = $derived.by(() => {
    const mine = saved.data?.items;
    const ids = new Set(mine?.map((station) => station.id));
    const byFound = new Map(mine?.map((station) => [station.foundId, station.id]));
    return ({ id, savedId }: { id: string; savedId?: string }) =>
      byFound.get(id) ?? (savedId && (!mine || ids.has(savedId)) ? savedId : undefined);
  });

  /** By name, after a way to choose none. The current one is there, also if the server doesn't list it. */
  function choices(list: { value: string; label: string }[] = [], current: string) {
    const known = !current || list.some((choice) => choice.value === current);
    const all = known ? [...list] : [...list, { value: current, label: current }];
    all.sort((a, b) => a.label.localeCompare(b.label));
    return [{ value: '', label: 'Any' }, ...all];
  }

  function search(change: { q?: string; country?: string; tag?: string }) {
    const query = new URLSearchParams();
    for (const [name, value] of Object.entries({ q, country, tag, ...change })) {
      if (value) query.set(name, value);
    }
    router.go(`/radio/search${query.size ? `?${query}` : ''}`, { replace: true });
  }

  function retry() {
    void finder.load();
    if (!countries.data) void countries.load();
    if (!genres.data) void genres.load();
  }
</script>

<RadioTabs tab="Find stations" />
{#if off}
  <EmptyState text="Station search is off">
    <Button onclick={() => router.go('/settings')}>Open settings</Button>
  </EmptyState>
{:else if settings.problem && !settings.data}
  <EmptyState text={settings.problem.message}>
    <Button onclick={settings.load}>Try again</Button>
  </EmptyState>
{:else}
  <SearchField label="Station name" value={q} onchange={(text) => search({ q: text })} />
  <div class="filters">
    <Select
      label="Country"
      value={country}
      options={countryChoices}
      disabled={!countries.data}
      onchange={(code) => search({ country: code })}
    />
    <Select
      label="Genre"
      value={tag}
      options={genreChoices}
      disabled={!genres.data}
      onchange={(name) => search({ tag: name })}
    />
  </div>
  {#if finder.slow || !on}
    <Waiting patienceMs={finder.slow ? 0 : undefined} />
  {:else}
    <div role="status">
      {#if finder.problem}
        <EmptyState text={finder.problem}><Button onclick={retry}>Try again</Button></EmptyState>
      {:else if finder.items?.length === 0}
        <EmptyState text="No matches" />
      {/if}
    </div>
    {#if finder.items?.length && !finder.problem}
      <ul aria-label="Stations">
        {#each finder.items as station (station.id)}
          <li><FoundRow {station} savedId={savedAs(station)} /></li>
        {/each}
      </ul>
      {#if finder.more}<Button busy={finder.adding} onclick={finder.add}>Show more</Button>{/if}
    {/if}
  {/if}
{/if}

<style>
  .filters {
    display: flex;
    flex-wrap: wrap;
    gap: 8px 20px;
    margin-bottom: 14px;
  }

  .filters > :global(label) {
    min-width: 0;
  }

  .filters :global(select) {
    width: 190px;
    text-overflow: ellipsis;
  }

  ul {
    margin: 0 0 12px;
    padding: 0;
    list-style: none;
  }

  /* Side by side, with the label above. */
  @media (max-width: 599px) {
    .filters {
      flex-wrap: nowrap;
      gap: 10px;
    }

    .filters > :global(label) {
      flex: 1 1 0;
      flex-direction: column;
      align-items: stretch;
      gap: 4px;
    }

    .filters :global(select) {
      width: 100%;
    }
  }
</style>
