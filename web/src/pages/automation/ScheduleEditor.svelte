<script lang="ts">
  import { tick, untrack } from 'svelte';
  import { api, call, saveOr } from '$lib/api/client';
  import type { Weekday } from '$lib/api/types';
  import type { Content, ScheduleForm } from '$lib/automation.svelte';
  import { cut } from '$lib/bidi';
  import { clock } from '$lib/clock.svelte';
  import { length } from '$lib/format';
  import { house } from '$lib/house.svelte';
  import { resource } from '$lib/resource.svelte';
  import { addDays, clockAt, dayName, offsetOf, shortDay, timeText, week } from '$lib/times';
  import { mounted } from '$lib/mounted';
  import { router } from '$lib/router.svelte';
  import { toasts } from '$lib/toasts.svelte';
  import Editor from '$lib/ui/Editor.svelte';
  import Segments from '$lib/ui/Segments.svelte';
  import Select from '$lib/ui/Select.svelte';
  import Switch from '$lib/ui/Switch.svelte';
  import Unloaded from '$lib/ui/Unloaded.svelte';
  import { planned } from '../schedules/order';
  import Field from '../settings/Field.svelte';
  import ContentPart from './ContentPart.svelte';
  import ContentPicker from './ContentPicker.svelte';
  import { zonesFor } from './kinds';
  import Part from './Part.svelte';
  import Picked from './Picked.svelte';
  import {
    check,
    draftOf,
    limitsOf,
    maxName,
    placeOf,
    planOf,
    type Draft,
    type Field as Place,
    type Problem,
    type Repeat,
  } from './plan';
  import VolumeRow from './VolumeRow.svelte';
  import ZonesDialog from './ZonesDialog.svelte';

  let { form, onclose }: { form: ScheduleForm; onclose: () => void } = $props();

  const lengths = [15, 30, 45, 60, 90, 120, 180, 240, 360, 480, 720];
  const fades = [0, 1, 2, 5, 10, 15, 20, 30, 45, 60];

  let draft = $state<Draft>(untrack(() => draftOf(form)));
  const before = untrack(() => JSON.stringify(draft));
  let problem = $state.raw<Problem | null>(null);
  let busy = $state(false);
  /** What the dialog above the form asks for. */
  let choosing = $state<'content' | 'zones' | null>(null);
  let nameField = $state<HTMLInputElement>();
  const here = mounted();

  // Scenes say whether they end by themselves, and the list has the server's time zone.
  const scenes = resource(() => call(api.GET('/api/v1/scenes')), ['scenes']);
  const schedules = resource(() => call(api.GET('/api/v1/schedules')), ['schedules']);

  const item = $derived(
    draft.content?.sceneId
      ? scenes.data?.items.find((scene) => scene.id === draft.content?.sceneId)?.item
      : draft.content?.item,
  );
  /** Without the scenes, nobody knows what the form can offer. */
  const waits = $derived(!!draft.content?.sceneId && !scenes.data);
  const can = $derived(limitsOf(draft, item));
  /** Zones that are gone at the moment stay in the schedule. */
  const zoneIds = $derived(house.sort(draft.zoneIds));

  const offset = $derived(schedules.data ? offsetOf(schedules.data.now) : null);
  const now = $derived(clockAt(clock.now, offset ?? -new Date().getTimezoneOffset()));
  /** A person elsewhere must know which clock counts. */
  const elsewhere = $derived(offset !== null && offset !== -new Date(clock.now).getTimezoneOffset());
  /** The next day on which the start is still to come, until someone chooses another. */
  const date = $derived(
    draft.date || (draft.start > now.slice(11) ? now.slice(0, 10) : addDays(now.slice(0, 10), 1)),
  );

  const problemAt = (field: Place) => (problem?.field === field ? problem.text : '');

  function change(what: Partial<Draft>) {
    draft = { ...draft, ...what };
    problem = null;
  }

  function pick(content: Content) {
    choosing = null;
    // A name that nobody typed follows what plays.
    const named = draft.name && draft.name !== cut(draft.content?.title ?? '', maxName);
    change({ content, name: named ? draft.name : cut(content.title, maxName) });
  }

  /** Keeps those that are gone at the moment. */
  function pickZones(picked: string[]) {
    choosing = null;
    change({ zoneIds: [...picked, ...draft.zoneIds.filter((id) => !house.zone(id))] });
  }

  function flip(day: Weekday) {
    const { weekdays } = draft;
    change({ weekdays: weekdays.includes(day) ? weekdays.filter((d) => d !== day) : [...weekdays, day] });
  }

  /** With what is wrong below it. */
  async function showName() {
    nameField?.focus();
    await tick();
    nameField?.parentElement?.scrollIntoView({ block: 'nearest' });
  }

  async function save() {
    problem = check(draft, item);
    if (problem?.field === 'name') await showName();
    if (problem) return;
    busy = true;
    try {
      // Someone could have turned it off or on meanwhile, such as in the list of another tab.
      const saved = schedules.data?.items.find((one) => one.id === form.id) ?? form.from;
      const body = planOf(draft, item, { enabled: !form.id || (saved?.enabled ?? true), date });
      // One that runs once is off after its time. With a new time it plays again, but people can also have turned it off.
      if (saved?.date && !planned(saved, now) && planned(body, now)) body.enabled = true;
      const create = () => call(api.POST('/api/v1/schedules', { body }));
      const { id } = form;
      await (id
        ? saveOr(() => call(api.PUT('/api/v1/schedules/{id}', { params: { path: { id } }, body })), create)
        : create());
      if (here()) onclose();
      if (router.path !== '/schedules') toasts.show('Schedule saved');
    } catch (error) {
      const text = (error as Error).message;
      const field = placeOf(text);
      problem = { field, text };
      if (field === 'name') await showName();
      if (field === 'other') toasts.error(error);
    } finally {
      busy = false;
    }
  }

  const choices = (all: number[], one: number) => [...new Set([...all, one])].sort((a, b) => a - b);
  /** When the music ends, at a time, or after so many minutes. */
  const ends = $derived([
    ...(can.endless ? [] : [{ value: 'music', label: 'With the music' }]),
    { value: 'time', label: 'At a time' },
    ...choices(lengths, draft.length).map((n) => ({ value: `${n}`, label: `After ${length(n * 60)}` })),
  ]);
  const repeats: { value: Repeat; label: string }[] = [
    { value: 'off', label: 'Off' },
    { value: 'all', label: 'All' },
    { value: 'one', label: 'One song' },
  ];
</script>

<Editor
  title={form.id ? 'Edit schedule' : 'New schedule'}
  action="Save schedule"
  {busy}
  disabled={waits}
  changed={JSON.stringify(draft) !== before}
  onsave={save}
  {onclose}
>
  <ContentPart
    content={draft.content}
    problem={problemAt('content')}
    onclick={() => (choosing = 'content')}
  />
  {#if waits}<Unloaded resource={scenes} />{/if}

  {#if can.zones}
    <Part label="Zones" problem={problemAt('zones')}>
      <Picked
        action="Choose zones"
        title={house.title(zoneIds)}
        onclick={() => (choosing = 'zones')}
      />
    </Part>
  {/if}

  <Part label="Days" problem={problemAt('day')}>
    <Segments
      label="How often"
      value={draft.once ? 'once' : 'weekly'}
      options={[
        { value: 'weekly', label: 'Every week' },
        { value: 'once', label: 'Once' },
      ]}
      onchange={(value) => change({ once: value === 'once' })}
    />
    {#if draft.once}
      <input
        type="date"
        aria-label="Date"
        min={now.slice(0, 10)}
        value={date}
        onchange={(event) => change({ date: event.currentTarget.value })}
      />
    {:else}
      <div class="days">
        {#each week() as day (day)}
          <button
            type="button"
            aria-label={dayName(day)}
            aria-pressed={draft.weekdays.includes(day)}
            onclick={() => flip(day)}>{shortDay(day)}</button
          >
        {/each}
      </div>
    {/if}
  </Part>

  <Part label="Time" problem={problemAt('time')}>
    <div class="times">
      <label>
        <span>Start</span>
        <input
          type="time"
          value={draft.start}
          onchange={(event) => change({ start: event.currentTarget.value })}
        />
      </label>
      {#if !can.brief}
        <Select
          label="End"
          value={can.ends === 'length' ? `${draft.length}` : can.ends}
          options={ends}
          onchange={(value) =>
            change(
              value === 'music' || value === 'time'
                ? { ends: value }
                : { ends: 'length', length: Number(value) },
            )}
        />
        {#if can.ends === 'time'}
          <input
            type="time"
            aria-label="End time"
            value={draft.end}
            onchange={(event) => change({ end: event.currentTarget.value })}
          />
        {/if}
      {/if}
    </div>
    {#if elsewhere}<p class="muted">Server time {timeText(now)}</p>{/if}
  </Part>

  {#if can.volume}
    <div class="settings">
      <Switch label="Set volume" on={draft.setsVolume} onchange={async (on) => change({ setsVolume: on })} />
      {#if draft.setsVolume}
        <VolumeRow label="Volume" value={draft.volume} onchange={(volume) => change({ volume })} />
      {/if}
      <Select
        label="Fade in"
        value={`${draft.fadeIn}`}
        options={choices(fades, draft.fadeIn).map((n) => ({
          value: `${n}`,
          label: n ? length(n * 60) : 'None',
        }))}
        onchange={(value) => change({ fadeIn: Number(value) })}
      />
    </div>
  {/if}

  {#if can.songs}
    <div class="settings">
      {#if can.order}
        <Switch label="Shuffle" on={draft.shuffle} onchange={async (shuffle) => change({ shuffle })} />
      {/if}
      <Select
        label="Repeat"
        value={can.repeat}
        options={can.order ? repeats : repeats.filter(({ value }) => value !== 'all')}
        onchange={(repeat) => change({ repeat })}
      />
    </div>
  {/if}

  <Field
    label="Name"
    maxlength={maxName}
    problem={problemAt('name')}
    value={draft.name}
    bind:element={nameField}
    oninput={(event) => change({ name: event.currentTarget.value })}
  />
  {#if problem?.field === 'other'}<p class="problem">{problem.text}</p>{/if}
</Editor>

{#if choosing === 'content'}
  <ContentPicker all onpick={pick} onclose={() => (choosing = null)} />
{:else if choosing}
  <ZonesDialog
    {zoneIds}
    among={zonesFor(draft.content)}
    onpick={pickZones}
    onclose={() => (choosing = null)}
  />
{/if}

<style>
  input[type='date'],
  input[type='time'] {
    min-height: var(--tap);
    padding: 0 14px;
    border: 1.5px solid var(--line);
    border-radius: 12px;
    background: var(--panel);
    font-size: 17px;
  }

  .days {
    display: grid;
    grid-template-columns: repeat(7, minmax(0, 1fr));
    gap: 4px;
  }

  .days button {
    min-height: 48px;
    padding: 0;
    border: 0;
    border-radius: 12px;
    background: var(--card);
    font-size: 15px;
    font-weight: var(--bold);
  }

  .days [aria-pressed='true'] {
    background: var(--accent);
    color: var(--on-accent);
    box-shadow: var(--chosen);
  }

  @media (hover: hover) {
    .days [aria-pressed='false']:hover {
      background: var(--raised);
    }
  }

  .times {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 10px 18px;
  }

  .times label {
    display: flex;
    align-items: center;
    gap: 8px;
  }

  .times span {
    color: var(--muted);
    font-size: var(--size-s);
  }

  .settings {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }

  .muted {
    font-size: var(--size-s);
  }

  .problem {
    color: var(--danger);
  }
</style>
