<script lang="ts">
  import { isolated } from '$lib/bidi';
  import { api, call } from '$lib/api/client';
  import type { Settings } from '$lib/api/types';
  import { count } from '$lib/format';
  import { house } from '$lib/house.svelte';
  import { install } from '$lib/install.svelte';
  import { icons } from '$lib/icons';
  import { resource } from '$lib/resource.svelte';
  import { session } from '$lib/session.svelte';
  import { theme, type ThemeChoice } from '$lib/theme.svelte';
  import { toasts } from '$lib/toasts.svelte';
  import Button from '$lib/ui/Button.svelte';
  import Dialog from '$lib/ui/Dialog.svelte';
  import PageHeader from '$lib/ui/PageHeader.svelte';
  import { drawings } from './glyphs';
  import Row from './Row.svelte';
  import SchemePicker from './SchemePicker.svelte';
  import Section from './Section.svelte';
  import Segments from '$lib/ui/Segments.svelte';
  import Switch from '$lib/ui/Switch.svelte';
  import Unloaded from '$lib/ui/Unloaded.svelte';

  let explaining = $state(false);

  const themes: { value: ThemeChoice; label: string }[] = [
    { value: 'system', label: 'Automatic' },
    { value: 'dark', label: 'Dark' },
    { value: 'light', label: 'Light' },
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
  <Row href="/settings/backup" icon={drawings.backup} title="Backup" />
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
  <Unloaded resource={general} />
</Section>

<Section title="Appearance">
  <Segments label="Appearance" value={theme.choice} options={themes} onchange={(choice) => theme.set(choice)} />
</Section>

<Section title="Color scheme">
  <SchemePicker />
</Section>

{#if install.possible}
  <Section>
    <Row
      icon={drawings.phone}
      title="Install app"
      onclick={() => (install.byHand ? (explaining = true) : void install.ask())}
    />
  </Section>
{/if}

{#if session.passwordSet}
  <Button onclick={logout}>Sign out</Button>
{/if}

<p class="muted">
  Yamusi {session.version} · <a href="https://github.com/ethanpil/yamusi">Source code</a>
</p>

<Dialog open={explaining} title="Install app" onclose={() => (explaining = false)}>
  Open your browser's Share menu, and tap <strong>Add to Home Screen</strong>.
  {#snippet actions()}
    <Button variant="primary" onclick={() => (explaining = false)}>Close</Button>
  {/snippet}
</Dialog>

<style>
  p {
    margin-top: 18px;
    font-size: var(--size-s);
  }

  a {
    display: inline-block;
    padding: 12px 0;
  }
</style>
