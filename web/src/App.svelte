<script lang="ts">
  import { onMount } from 'svelte';
  import { live } from '$lib/live.svelte';
  import { questions } from '$lib/questions.svelte';
  import { router } from '$lib/router.svelte';
  import { session } from '$lib/session.svelte';
  import { toasts } from '$lib/toasts.svelte';
  import QuestionDialog from '$lib/ui/QuestionDialog.svelte';
  import Shell from '$lib/ui/Shell.svelte';
  import { findPage, pages } from './pages';
  import Login from './pages/Login.svelte';
  import NotFound from './pages/NotFound.svelte';
  import Unreachable from './pages/Unreachable.svelte';

  const nav = pages.flatMap((page) => (page.nav ? [{ label: page.nav, href: page.path }] : []));
  const found = $derived(findPage(router.path));

  onMount(() => {
    void session.refresh();
    return router.start();
  });

  $effect(() => {
    if (router.path === '/') router.go(pages[0].path, { replace: true });
  });

  $effect(() => {
    if (session.status !== 'ready') return;
    live.start();
    return () => live.stop();
  });
</script>

{#if session.status === 'login'}
  <Login />
{:else if session.status === 'unreachable'}
  <Unreachable />
{:else if session.status === 'ready'}
  <Shell {nav} path={router.path} connection={live.status} {toasts}>
    {#if found}
      <found.page.component params={found.params} />
    {:else}
      <NotFound />
    {/if}
  </Shell>
  <QuestionDialog {questions} />
{/if}
