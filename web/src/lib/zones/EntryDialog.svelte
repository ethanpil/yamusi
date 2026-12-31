<script lang="ts">
  // Changes a group, or the name and icon of a receiver, or saves a new group.
  import { direction, isolated } from '$lib/bidi';
  import { api, call } from '$lib/api/client';
  import type { IconName } from '$lib/api/types';
  import { house, type Entry } from '$lib/house.svelte';
  import { mounted } from '$lib/mounted';
  import { questions } from '$lib/questions.svelte';
  import { router } from '$lib/router.svelte';
  import { toasts } from '$lib/toasts.svelte';
  import Button from '$lib/ui/Button.svelte';
  import Dialog from '$lib/ui/Dialog.svelte';
  import IconPicker from '$lib/ui/IconPicker.svelte';

  interface Props {
    /** What to change. For a new group, give the zones that start in it instead, if any. */
    entry?: Entry;
    zoneIds?: string[];
    onclose: () => void;
  }

  let { entry, zoneIds = entry?.zoneIds ?? [], onclose }: Props = $props();

  const receiver = $derived(entry?.kind === 'receiver');
  // svelte-ignore state_referenced_locally
  let chosen = $state(zoneIds);
  // svelte-ignore state_referenced_locally (the form starts from it, and then belongs to the person)
  let name = $state(entry?.name ?? '');
  // svelte-ignore state_referenced_locally
  let icon = $state<IconName>(entry && entry.icon !== 'Home' ? entry.icon : 'Living');
  let problem = $state('');
  let busy = $state(false);
  const id = $props.id();
  const here = mounted();
  /** Zones that are gone at the moment stay in the group. */
  const gone = $derived(
    house.groups.find((group) => group.id === entry?.id)?.zoneIds.filter((id) => !house.zone(id)) ?? [],
  );

  const visit = router.visits;
  $effect(() => {
    if (router.visits !== visit) onclose(); // Such as with Back.
  });

  async function save(event: SubmitEvent) {
    event.preventDefault();
    problem = ''; // From the last try.
    if (!receiver) {
      if (!name.trim()) problem = 'Enter a name.';
      else if (!chosen.length && !gone.length) problem = 'Choose at least one zone.';
      if (problem) return;
    }
    await send(async () => {
      if (!entry) {
        await call(api.POST('/api/v1/groups', { body: { name: name.trim(), icon, zoneIds: chosen } }));
        return;
      }
      const params = { path: { id: entry.id } };
      if (receiver) {
        // An unchanged default name must stay the default.
        const changed = name.trim() === entry.name ? undefined : name.trim();
        await call(api.PATCH('/api/v1/receivers/{id}', { params, body: { name: changed, icon } }));
        return;
      }
      const body = { name: name.trim(), icon, zoneIds: [...chosen, ...gone] };
      await call(api.PUT('/api/v1/groups/{id}', { params, body }));
    });
  }

  async function remove() {
    if (!entry) return;
    const { id } = entry; // Back can close the form behind the question.
    const answer = await questions.ask({
      title: `Delete ${isolated(entry.name)}?`,
      body: "This can't be undone.",
      options: [{ id: 'delete', label: 'Delete group' }],
    });
    if (!answer) return;
    await send(() => call(api.DELETE('/api/v1/groups/{id}', { params: { path: { id } } })));
  }

  async function send(request: () => Promise<unknown>) {
    if (busy) return;
    busy = true;
    try {
      await request();
      if (here()) onclose();
    } catch (error) {
      toasts.error(error);
      problem = (error as Error).message;
    } finally {
      busy = false;
    }
  }
</script>

<Dialog open title={!entry ? 'New group' : receiver ? 'Edit receiver' : 'Edit group'} {onclose}>
  <form {id} onsubmit={save} novalidate>
    <label for={`${id}-name`}>Name</label>
    <input
      id={`${id}-name`}
      type="text"
      dir="auto"
      maxlength="60"
      autocomplete="off"
      placeholder={receiver ? house.receiver(entry?.id ?? '')?.model : undefined}
      aria-invalid={problem ? true : undefined}
      aria-describedby={`${id}-problem`}
      bind:value={name}
      oninput={() => (problem = '')}
    />
    <p id={`${id}-problem`} class="problem" role="alert">{problem}</p>
    {#if receiver}
      <a href={`/settings/receivers/${encodeURIComponent(entry?.id ?? '')}`} onclick={onclose}>
        Zone settings
      </a>
    {:else}
      <div class="zones" role="group" aria-label="Zones">
        {#each house.everywhere.zoneIds as zoneId (zoneId)}
          <label class={{ on: chosen.includes(zoneId) }}>
            <input
              type="checkbox"
              value={zoneId}
              bind:group={chosen}
              onchange={() => (problem = '')}
            />
            <span dir={direction(house.name(zoneId))}>{house.name(zoneId)}</span>
          </label>
        {/each}
      </div>
    {/if}
    <IconPicker bind:value={icon} {receiver} />
  </form>
  {#snippet actions()}
    <Button variant="primary" type="submit" form={id} {busy}>
      {receiver ? 'Save receiver' : 'Save group'}
    </Button>
    <div class="others">
      <Button variant="plain" onclick={onclose}>Cancel</Button>
      {#if entry?.kind === 'group'}
        <Button variant="plain" onclick={remove}>Delete group</Button>
      {/if}
    </div>
  {/snippet}
</Dialog>

<style>
  form {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }

  form > label {
    font-weight: var(--bold);
  }

  form > input {
    min-height: 48px;
    padding: 0 14px;
    border: 1.5px solid var(--line);
    border-radius: 12px;
    background: var(--panel);
    font-size: 17px;
  }

  .problem {
    color: var(--danger);
  }

  .problem:empty {
    display: none;
  }

  .others {
    display: flex;
  }

  .others > :global(.button) {
    flex: 1;
  }

  a {
    display: flex;
    align-items: center;
    align-self: flex-start;
    min-height: var(--tap);
  }

  /* The tiles look like those of the icons. */
  .zones {
    display: grid;
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 6px;
    margin-bottom: 6px;
    padding: 0 3px;
  }

  .zones label {
    position: relative;
    display: flex;
    align-items: center;
    justify-content: center;
    min-height: 48px;
    padding: 4px 8px;
    border: 2px solid transparent;
    border-radius: 12px;
    background: var(--panel);
    line-height: 1.2;
    text-align: center;
    overflow-wrap: anywhere;
    cursor: pointer;
  }

  .zones .on {
    border-color: var(--strong);
    background: var(--picked);
    color: var(--on-picked);
  }

  .zones input {
    position: absolute;
    inset: 0;
    margin: 0;
    opacity: 0;
    cursor: pointer;
  }

  .zones label:has(:focus-visible) {
    outline: 3px solid var(--focus);
  }
</style>
