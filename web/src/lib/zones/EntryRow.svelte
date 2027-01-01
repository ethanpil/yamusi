<script lang="ts">
  // Everywhere, a group, or all zones of a receiver.
  import { direction, isolated, plain } from '$lib/bidi';
  import { house, type Entry } from '$lib/house.svelte';
  import { iconPath } from '$lib/icons';
  import { count } from '$lib/format';
  import { questions } from '$lib/questions.svelte';
  import type { Selection } from '$lib/selection.svelte';
  import { glyphs } from '$lib/ui/glyphs';
  import Icon from '$lib/ui/Icon.svelte';

  interface Props {
    entry: Entry;
    selection: Selection;
    /** Adds an Edit button while it is selected. */
    onedit?: () => void;
    /** Runs once people said yes to every zone. */
    onall?: () => void;
  }

  let { entry, selection, onedit, onall }: Props = $props();

  const on = $derived(selection.is(entry.zoneIds));
  const receiver = $derived(entry.kind === 'receiver' ? house.receiver(entry.id) : undefined);
  const problem = $derived(receiver?.problem ?? (receiver?.online === false ? 'Offline' : ''));
  const detail = $derived(
    entry.kind === 'everywhere'
      ? count(entry.zoneIds.length, 'zone')
      : entry.kind === 'receiver'
        ? plain(entry.zoneIds.map((id) => isolated(house.zone(id)?.name ?? '')).join(' + '))
        : house.names(entry.zoneIds),
  );
  /** More names than this are a wall of text. */
  const maxNames = 8;

  async function pick() {
    if (entry.kind === 'everywhere' && !on) {
      const { length } = entry.zoneIds;
      const affected = length > maxNames ? count(length, 'zone') : house.names(entry.zoneIds);
      const answer = await questions.ask({
        title: 'Play to every zone on all devices?',
        body: `Your controls will affect ${affected}.`,
        options: [{ id: 'all', label: 'Yes, everywhere' }],
      });
      if (!answer) return;
      selection.set(entry.zoneIds);
      onall?.();
      return;
    }
    selection.pick(entry.zoneIds);
  }
</script>

<div class={['entry', { on }]}>
  <button
    type="button"
    class="name"
    aria-pressed={selection.pressed(entry.zoneIds)}
    disabled={!selection.canPick(entry.zoneIds)}
    onclick={pick}
  >
    <Icon d={iconPath(entry.icon)} size={26} />
    <span class="text">
      <strong dir={entry.kind === 'receiver' ? undefined : 'auto'}>
        {entry.kind === 'receiver' ? `${isolated(entry.name)}, all zones` : entry.name}
      </strong>
      <span dir={direction(detail)}>{detail}</span>
    </span>
  </button>
  {#if on && onedit}
    <button type="button" class="edit" aria-label={`Edit ${isolated(entry.name)}`} onclick={onedit}>
      Edit
    </button>
  {/if}
</div>
{#if problem}
  <p><Icon d={glyphs.warning} size={18} /> {problem}</p>
{/if}

<style>
  .entry {
    display: flex;
    align-items: center;
    border-radius: var(--radius);
    background: var(--card);
  }

  .on {
    background: var(--accent);
    color: var(--on-accent);
    box-shadow: var(--chosen);
    --focus: var(--on-accent);
  }

  button {
    border: 0;
    border-radius: var(--radius);
    background: none;
  }

  button:focus-visible {
    outline-offset: -3px;
  }

  .name {
    flex: 1;
    display: flex;
    align-items: center;
    gap: 12px;
    min-width: 0;
    min-height: 60px;
    padding: 8px 14px;
    text-align: left;
  }

  .name :global(svg) {
    flex: none;
  }

  .text {
    min-width: 0;
    overflow-wrap: anywhere;
  }

  strong {
    display: block;
    font-size: 17px;
    line-height: 1.2;
  }

  .text span {
    display: block;
    color: var(--muted);
    font-size: var(--size-s);
    line-height: 1.3;
  }

  .on .text span {
    color: inherit;
  }

  @media (hover: hover) {
    .entry:not(.on) .name:hover:enabled {
      background: var(--raised);
    }
  }

  .edit {
    flex: none;
    min-height: var(--tap);
    padding: 0 14px;
    font-size: var(--size-s);
    font-weight: var(--bold);
    text-decoration: underline;
  }

  p {
    display: flex;
    gap: 8px;
    padding: 4px 14px;
    font-size: var(--size-s);
  }

  p :global(svg) {
    flex: none;
  }
</style>
