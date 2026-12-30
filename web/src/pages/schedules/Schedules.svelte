<script lang="ts">
  import { actions } from '$lib/actions.svelte';
  import { api, call } from '$lib/api/client';
  import type { Schedule } from '$lib/api/types';
  import { automation } from '$lib/automation.svelte';
  import { isolated } from '$lib/bidi';
  import { clock } from '$lib/clock.svelte';
  import { facts } from '$lib/format';
  import { house } from '$lib/house.svelte';
  import { questions } from '$lib/questions.svelte';
  import { resource } from '$lib/resource.svelte';
  import { addMinutes, clockAt, dateText, daysText, momentText, offsetOf, rangeText, timeText } from '$lib/times';
  import { toasts } from '$lib/toasts.svelte';
  import Button from '$lib/ui/Button.svelte';
  import EmptyState from '$lib/ui/EmptyState.svelte';
  import Loaded from '$lib/ui/Loaded.svelte';
  import Menu, { type MenuItem } from '$lib/ui/Menu.svelte';
  import PageHeader from '$lib/ui/PageHeader.svelte';
  import Switch from '$lib/ui/Switch.svelte';
  import Entry from '../automation/Entry.svelte';
  import { contentTopics, iconOf } from '../automation/kinds';
  import List from '../automation/List.svelte';
  import { contentOf } from '../automation/plan';
  import { inOrder, planned } from './order';

  const schedules = resource(() => call(api.GET('/api/v1/schedules')), ['schedules', ...contentTopics]);

  const offset = $derived(schedules.data ? offsetOf(schedules.data.now) : 0);
  /** What the server's clock shows. It only changes every minute, unlike the clock. */
  const now = $derived(clockAt(clock.now, offset));
  const elsewhere = $derived(!!schedules.data && offset !== -new Date(clock.now).getTimezoneOffset());
  const items = $derived(inOrder(schedules.data?.items ?? [], now));

  function when({ date, weekdays = [], start, length, ...one }: Schedule): string {
    const end = one.end ?? (length && addMinutes(start, length));
    const times = end ? rangeText(start, end) : timeText(start);
    return facts(date ? dateText(date, now) : daysText(weekdays), times);
  }

  function what({ name, itemName, sceneId, zoneIds = [] }: Schedule): string {
    return facts(itemName !== name && itemName, sceneId ? 'Scene' : isolated(house.title(zoneIds)));
  }

  /** In the middle of a line, "Today" isn't a name like "Fri". */
  const inLine = (day: string) => day.replace(/^To/, 'to');

  /** Always a line, so that the rows below stay in place when someone taps the switch. */
  function next(one: Schedule): string {
    const { enabled, date, skipped, next } = one;
    if (!enabled) return date && !planned(one, now) ? 'Finished' : 'Off';
    if (date && next) return 'Once';
    const start = next && `Next ${inLine(momentText(next, now))}`;
    if (skipped) return facts(`Skips ${inLine(dateText(skipped, now))}`, start);
    return start ?? 'Finished';
  }

  /** One that never starts again only says what it does now. A schedule that runs once is off from its start on. */
  const ending = ({ running, enabled }: Schedule) => running && !enabled;

  function news({ running, endsAt }: Schedule): string | undefined {
    if (!running) return undefined;
    return endsAt ? `Playing until ${timeText(endsAt)}` : 'Playing';
  }

  async function send(request: Promise<unknown>) {
    try {
      await request;
      await schedules.load();
    } catch (error) {
      toasts.error(error);
    }
  }

  const flip = ({ id }: Schedule, enabled: boolean) =>
    send(call(api.PATCH('/api/v1/schedules/{id}', { params: { path: { id } }, body: { enabled } })));

  function skip({ id }: Schedule, on: boolean) {
    const params = { path: { id } };
    const path = '/api/v1/schedules/{id}/skip';
    void send(call(on ? api.POST(path, { params }) : api.DELETE(path, { params })));
  }

  async function remove({ id, name }: Schedule) {
    const answer = await questions.ask({
      title: `Delete ${isolated(name)}?`,
      body: "This can't be undone.",
      options: [{ id: 'delete', label: 'Delete schedule' }],
    });
    if (answer) await send(call(api.DELETE('/api/v1/schedules/{id}', { params: { path: { id } } })));
  }

  function menu(one: Schedule): MenuItem[] {
    return [
      { label: 'Edit', run: () => automation.editSchedule(one) },
      one.skipped
        ? { label: "Don't skip", run: () => skip(one, false) }
        : { label: 'Skip next time', run: () => skip(one, true), disabled: !one.next },
      { label: 'Start now', run: () => void actions.runSchedule(one), disabled: one.missing },
      { label: 'Duplicate', run: () => automation.copySchedule(one) },
      { label: 'Delete schedule', run: () => void remove(one), danger: true },
    ];
  }
</script>

{#snippet add()}
  <Button variant="primary" onclick={() => automation.addSchedule()}>New schedule</Button>
{/snippet}

<PageHeader
  title="Schedules"
  detail={elsewhere && items.length ? `Server time ${timeText(now)}` : undefined}
  actions={items.length ? add : undefined}
/>
<Loaded resource={schedules}>
  {#snippet children()}
    {#if items.length}
      <List label="Schedules">
        {#each items as one (one.id)}
          <li>
            <Entry
              icon={iconOf(contentOf(one))}
              title={one.name}
              lines={ending(one) ? [when(one), what(one)] : [when(one), what(one), next(one)]}
              news={news(one)}
              problem={one.missing ? 'What it plays was deleted' : undefined}
              quiet={!one.enabled && !one.running}
              onclick={() => automation.editSchedule(one)}
            >
              {#snippet end()}
                <Switch label={isolated(one.name)} bare on={one.enabled} onchange={(on) => flip(one, on)} />
                <Menu label={`More for ${isolated(one.name)}`} items={menu(one)} />
              {/snippet}
            </Entry>
          </li>
        {/each}
      </List>
    {:else}
      <EmptyState text="No schedules yet">{@render add()}</EmptyState>
    {/if}
  {/snippet}
</Loaded>
