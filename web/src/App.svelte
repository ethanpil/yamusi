<script lang="ts">
  import { onMount, untrack } from 'svelte';
  import { announcer } from '$lib/announce/announcer.svelte';
  import { chooser } from '$lib/chooser.svelte';
  import { house } from '$lib/house.svelte';
  import { live } from '$lib/live.svelte';
  import { watchNotices } from '$lib/notices';
  import NowPlaying from '$lib/player/NowPlaying.svelte';
  import PlayerBar from '$lib/player/PlayerBar.svelte';
  import { playerView } from '$lib/player/view.svelte';
  import { playlists } from '$lib/playlists.svelte';
  import { questions } from '$lib/questions.svelte';
  import { router } from '$lib/router.svelte';
  import { selection } from '$lib/selection.svelte';
  import { session } from '$lib/session.svelte';
  import { toasts } from '$lib/toasts.svelte';
  import { whenIdle } from '$lib/update';
  import QuestionDialog from '$lib/ui/QuestionDialog.svelte';
  import Shell from '$lib/ui/Shell.svelte';
  import ChooserDialog from '$lib/zones/ChooserDialog.svelte';
  import ZoneList from '$lib/zones/ZoneList.svelte';
  import { findPage, nav, redirects } from './pages';
  import AnnounceDialog from './pages/announcements/AnnounceDialog.svelte';
  import NameDialog from './pages/announcements/NameDialog.svelte';
  import AutomationEditors from './pages/automation/Editors.svelte';
  import Login from './pages/Login.svelte';
  import PickerDialog from './pages/playlists/PickerDialog.svelte';
  import RestoreDialog from './pages/settings/RestoreDialog.svelte';
  import SearchBar from './pages/search/SearchBar.svelte';
  import { searching } from './pages/search/searching.svelte';
  import NotFound from './pages/NotFound.svelte';
  import Unreachable from './pages/Unreachable.svelte';

  /** Only one zone, or none, leaves nothing to add. */
  const hint = $derived(house.zones.length > 1 ? 'Use + to add zones' : undefined);
  const found = $derived(findPage(router.path));

  $effect(() => searching.watch());

  onMount(() => {
    void session.refresh();
    return router.start();
  });

  /** The proper address, if this one leads elsewhere or has a slash too many. */
  const goal = $derived.by(() => {
    const path = router.path.replace(/\/{2,}/g, '/').replace(/(.)\/$/, '$1');
    const to = redirects[path] ?? path;
    return to === router.path ? null : to + router.search;
  });

  $effect(() => {
    if (goal) router.go(goal, { replace: true });
  });

  $effect(() => {
    if (session.status !== 'ready') return;
    untrack(() => toasts.clear()); // Such as "Sign in first", from before the sign-in.
    // After a gap, the server can be another version.
    const stop = [watchNotices(), selection.watch(), live.onChanged([], () => void session.refresh())];
    live.start();
    return () => {
      live.stop();
      for (const end of stop) end();
    };
  });

  // Nobody reloads the page of a wall tablet. Without the server, a reload would end at an error of the browser.
  $effect(() => {
    if (session.outdated && live.status === 'open') return whenIdle(() => location.reload());
  });
</script>

{#if session.status === 'login'}
  <Login />
{:else if session.status === 'unreachable'}
  <Unreachable />
{:else if session.status === 'ready'}
  <Shell {nav} path={router.path} connection={live.status} test={house.test} {hint} {toasts}>
    {#if found}
      <found.page.component params={found.params} />
    {:else if !goal}
      <NotFound />
    {/if}
    {#snippet search()}<SearchBar above />{/snippet}
    {#snippet zones()}<ZoneList />{/snippet}
    {#snippet player({ compact, openZones })}
      <PlayerBar {compact} {openZones} />
      {#if playerView.open}
        <NowPlaying
          onclose={() => (playerView.open = false)}
          openZones={compact ? openZones : undefined}
        />
      {/if}
    {/snippet}
  </Shell>
  {#if announcer.step !== 'closed'}<AnnounceDialog {announcer} />{/if}
  {#if announcer.naming}
    <NameDialog
      title="Save announcement"
      value={announcer.suggested}
      action="Save"
      onsave={(name) => announcer.save(name)}
      onclose={() => (announcer.naming = null)}
    />
  {/if}
  <ChooserDialog {chooser} />
  <PickerDialog {playlists} />
  <AutomationEditors />
  <RestoreDialog />
  <QuestionDialog {questions} />
{/if}
