<script lang="ts">
  import { actions } from '$lib/actions.svelte';
  import { api, call } from '$lib/api/client';
  import type { Scene } from '$lib/api/types';
  import { automation } from '$lib/automation.svelte';
  import { isolated } from '$lib/bidi';
  import { facts } from '$lib/format';
  import { house } from '$lib/house.svelte';
  import { iconPath } from '$lib/icons';
  import { questions } from '$lib/questions.svelte';
  import { resource } from '$lib/resource.svelte';
  import { toasts } from '$lib/toasts.svelte';
  import Button from '$lib/ui/Button.svelte';
  import EmptyState from '$lib/ui/EmptyState.svelte';
  import { solids } from '$lib/ui/glyphs';
  import IconButton from '$lib/ui/IconButton.svelte';
  import Loaded from '$lib/ui/Loaded.svelte';
  import Menu from '$lib/ui/Menu.svelte';
  import PageHeader from '$lib/ui/PageHeader.svelte';
  import Entry from '../automation/Entry.svelte';
  import { contentTopics } from '../automation/kinds';
  import List from '../automation/List.svelte';

  const scenes = resource(() => call(api.GET('/api/v1/scenes')), contentTopics);
  let running = $state<string[]>([]);

  const title = (zones: Scene['zones']) => isolated(house.title(zones.map((zone) => zone.zoneId)));
  function detail({ itemName, zones }: Scene): string {
    const [on, off] = [zones.filter((zone) => !zone.off), zones.filter((zone) => zone.off)];
    return facts(itemName, on.length && title(on), off.length && `${title(off)} off`);
  }

  async function run(scene: Scene) {
    if (running.includes(scene.id)) return;
    running = [...running, scene.id];
    await actions.runScene(scene);
    running = running.filter((id) => id !== scene.id);
  }

  async function remove({ id, name }: Scene) {
    try {
      const { items } = await call(api.GET('/api/v1/schedules'));
      const used = items.filter((schedule) => schedule.sceneId === id).map((one) => isolated(one.name));
      const uses = used.length ? `Schedules that use it: ${used.join(', ')}. ` : '';
      const answer = await questions.ask({
        title: `Delete ${isolated(name)}?`,
        body: `${uses}This can't be undone.`,
        options: [{ id: 'delete', label: 'Delete scene' }],
      });
      if (answer) await call(api.DELETE('/api/v1/scenes/{id}', { params: { path: { id } } }));
    } catch (error) {
      toasts.error(error);
    }
  }
</script>

{#snippet add()}
  <Button variant="primary" onclick={() => automation.addScene()}>New scene</Button>
{/snippet}

<PageHeader title="Scenes" actions={scenes.data?.items.length ? add : undefined} />
<Loaded resource={scenes}>
  {#snippet children({ items })}
    {#if items.length}
      <List label="Scenes">
        {#each items as scene (scene.id)}
          <li>
            <Entry
              icon={iconPath(scene.icon)}
              title={scene.name}
              lines={[detail(scene)]}
              problem={scene.missing ? 'Its music was deleted' : undefined}
              onclick={() => automation.editScene(scene)}
            >
              {#snippet end()}
                <IconButton
                  label={`Start ${isolated(scene.name)}`}
                  icon={solids.play}
                  solid
                  size={20}
                  aria-busy={running.includes(scene.id) || undefined}
                  onclick={() => run(scene)}
                />
                <Menu
                  label={`More for ${isolated(scene.name)}`}
                  items={[
                    { label: 'Edit', run: () => automation.editScene(scene) },
                    {
                      label: 'Schedule',
                      run: () => automation.addSchedule({ sceneId: scene.id, title: scene.name }),
                    },
                    { label: 'Delete scene', run: () => void remove(scene), danger: true },
                  ]}
                />
              {/snippet}
            </Entry>
          </li>
        {/each}
      </List>
    {:else}
      <EmptyState text="No scenes yet">{@render add()}</EmptyState>
    {/if}
  {/snippet}
</Loaded>
