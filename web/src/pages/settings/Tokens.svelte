<script lang="ts">
  import { isolated } from '$lib/bidi';
  import { api, call } from '$lib/api/client';
  import { clock } from '$lib/clock.svelte';
  import { questions } from '$lib/questions.svelte';
  import { resource } from '$lib/resource.svelte';
  import { toasts } from '$lib/toasts.svelte';
  import Button from '$lib/ui/Button.svelte';
  import EmptyState from '$lib/ui/EmptyState.svelte';
  import { glyphs } from '$lib/ui/glyphs';
  import IconButton from '$lib/ui/IconButton.svelte';
  import Loaded from '$lib/ui/Loaded.svelte';
  import PageHeader from '$lib/ui/PageHeader.svelte';
  import { ago } from './ago';
  import FieldDialog from './FieldDialog.svelte';
  import { drawings } from './glyphs';
  import Row from './Row.svelte';
  import SecretDialog from './SecretDialog.svelte';
  import Section from './Section.svelte';

  const tokens = resource(() => call(api.GET('/api/v1/tokens')), ['tokens']);
  let adding = $state(false);
  let secret = $state('');

  async function add(name: string) {
    ({ secret } = await call(api.POST('/api/v1/tokens', { body: { name } })));
    await tokens.load();
  }

  async function remove(id: string, name: string) {
    const answer = await questions.ask({
      title: `Delete ${isolated(name)}?`,
      body: "Apps that use this token stop working. This can't be undone.",
      options: [{ id: 'delete', label: 'Delete token' }],
    });
    if (!answer) return;
    try {
      await call(api.DELETE('/api/v1/tokens/{id}', { params: { path: { id } } }));
      await tokens.load();
    } catch (error) {
      toasts.error(error);
    }
  }
</script>

<PageHeader title="API tokens" back={{ label: 'Settings', href: '/settings' }}>
  {#snippet actions()}
    <Button variant="primary" onclick={() => (adding = true)}>New token</Button>
  {/snippet}
</PageHeader>

<Loaded resource={tokens}>
  {#snippet children({ items })}
    <Section>
      {#each items as { id, name, lastUsedAt } (id)}
        <Row
          icon={drawings.key}
          title={name}
          detail={lastUsedAt ? `Used ${ago(Date.parse(lastUsedAt), clock.now)}` : 'Never used'}
        >
          {#snippet end()}
            <IconButton
              label={`Delete ${isolated(name)}`}
              icon={glyphs.close}
              onclick={() => remove(id, name)}
            />
          {/snippet}
        </Row>
      {:else}
        <EmptyState text="No tokens yet" />
      {/each}
    </Section>
  {/snippet}
</Loaded>

{#if adding}
  <FieldDialog
    title="New token"
    label="App name"
    action="Create token"
    required="Enter a name."
    input={{ maxlength: 60 }}
    onsave={add}
    onclose={() => (adding = false)}
  />
{:else if secret}
  <SecretDialog {secret} onclose={() => (secret = '')} />
{/if}
