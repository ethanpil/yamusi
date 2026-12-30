<script lang="ts">
  import { isolated } from '$lib/bidi';
  import { api, call } from '$lib/api/client';
  import type { Settings } from '$lib/api/types';
  import { count } from '$lib/format';
  import { house } from '$lib/house.svelte';
  import { icons } from '$lib/icons';
  import { resource } from '$lib/resource.svelte';
  import { session } from '$lib/session.svelte';
  import { theme, type ThemeChoice } from '$lib/theme.svelte';
  import { toasts } from '$lib/toasts.svelte';
  import Button from '$lib/ui/Button.svelte';
  import PageHeader from '$lib/ui/PageHeader.svelte';
  import { drawings } from './glyphs';
  import Row from './Row.svelte';
  import Section from './Section.svelte';
  import Switch from '$lib/ui/Switch.svelte';

  const themes: { id: ThemeChoice; label: string }[] = [
    { id: 'system', label: 'Automatic' },
    { id: 'dark', label: 'Dark' },
    { id: 'light', label: 'Light' },
  ];

  const folders = resource(() => call(api.GET('/api/v1/library/sources')));
  const tokens = resource(() => call(api.GET('/api/v1/tokens')), ['tokens']);
  const general = resource(() => call(api.GET('/api/v1/settings')), ['settings']);

  const offline = $derived(house.receivers.filter((receiver) => !receiver.online));
  const unread = $derived(folders.data?.items.filter((folder) => !folder.available) ?? []);
  const songs = $derived(folders.data?.items.reduce((sum, folder) => sum + folder.trackCount, 0));

  async function change(what: Partial<Settings>) {
    try {
      await call(api.PATCH('/api/v1/settings', { body: what }));
      await general.load();
    } catch (error) {
      toasts.error(error);
    }
  }

  async function logout() {
    try {
      await session.logout();
    } catch (error) {
      toasts.error(error);
    }
  }
</script>

<PageHeader title="Settings" />

<Section>
  <Row
    href="/settings/receivers"
    icon={icons.Receiver}
    title="Receivers and zones"
    detail={count(house.receivers.length, 'receiver')}
    problem={offline.length ? `Offline: ${offline.map((r) => isolated(r.name)).join(', ')}` : ''}
  />
  <Row
    href="/settings/groups"
    icon={drawings.groups}
    title="Groups"
    detail={house.groups.map((group) => isolated(group.name)).join(', ')}
  />
  <Row
    href="/settings/folders"
    icon={drawings.folder}
    title="Music folders"
    detail={songs === undefined ? '' : count(songs, 'song')}
    problem={unread.length ? `Can't read ${unread.map((folder) => isolated(folder.name)).join(', ')}` : ''}
  />
  <Row
    href="/settings/password"
    icon={drawings.lock}
    title="Password"
    detail={session.passwordSet ? 'On' : 'Off'}
  />
  <Row
    href="/settings/tokens"
    icon={drawings.key}
    title="API tokens"
    detail={tokens.data?.items.map((token) => isolated(token.name)).join(', ')}
  />
</Section>

<Section title="Online services">
  <Switch
    label="Find missing covers"
    detail="Sends album names to MusicBrainz"
    disabled={!general.data}
    on={general.data?.onlineArt ?? false}
    onchange={(onlineArt) => change({ onlineArt })}
  />
  <Switch
    label="Search radio stations"
    detail="Sends searches to Radio Browser"
    disabled={!general.data}
    on={general.data?.radioSearch ?? false}
    onchange={(radioSearch) => change({ radioSearch })}
  />
</Section>

<Section title="Appearance">
  <div class="themes" role="radiogroup" aria-label="Appearance">
    {#each themes as { id, label } (id)}
      <label class={{ on: theme.choice === id }}>
        <input
          type="radio"
          name="theme"
          checked={theme.choice === id}
          onchange={() => theme.set(id)}
        />
        {label}
      </label>
    {/each}
  </div>
</Section>

{#if session.passwordSet}
  <Button onclick={logout}>Sign out</Button>
{/if}

<p class="muted">
  Yamusi {session.version} · <a href="https://github.com/ethanpil/yamusi">Source code</a>
</p>

<style>
  .themes {
    display: flex;
    gap: 4px;
    padding: 4px;
    border-radius: 26px;
    background: var(--card);
  }

  label {
    position: relative;
    flex: 1;
    display: grid;
    place-items: center;
    min-height: var(--tap);
    border-radius: 22px;
    font-weight: var(--bold);
    cursor: pointer;
  }

  .on {
    color: var(--on-accent);
    background: var(--accent);
  }

  input {
    position: absolute;
    inset: 0;
    margin: 0;
    opacity: 0;
    cursor: pointer;
  }

  label:has(:focus-visible) {
    outline: 3px solid var(--focus);
    outline-offset: 2px;
  }

  p {
    margin-top: 18px;
    font-size: var(--size-s);
  }

  a {
    display: inline-block;
    padding: 12px 0;
  }
</style>
