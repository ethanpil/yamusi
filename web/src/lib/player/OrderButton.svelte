<script lang="ts">
  // Shuffle or Repeat, filled while it is on.
  import { actions } from '$lib/actions.svelte';
  import type { Stream } from '$lib/api/types';
  import { glyphs } from '$lib/ui/glyphs';
  import IconButton from '$lib/ui/IconButton.svelte';

  interface Props {
    kind: 'shuffle' | 'repeat';
    /** With a queue, or with the mode that the receiver reports for its own sources. */
    stream: Stream;
    /** The queue, if it isn't the stream's. */
    queue?: Stream['queue'];
  }

  let { kind, stream, queue = stream.queue }: Props = $props();

  const after = { off: 'all', all: 'one', one: 'off' } as const;
  const names = { off: 'Repeat', all: 'Repeat all', one: 'Repeat one' } as const;
  const repeat = $derived(queue?.repeat ?? (stream.repeat === 'one' || stream.repeat === 'all' ? stream.repeat : 'off'));
  // Receivers have more words for shuffle than on, such as "songs".
  const shuffle = $derived(queue?.shuffle ?? (stream.shuffle ?? 'off') !== 'off');
  /** Whether there is something to change. */
  const useful = $derived(!!queue || stream[kind] !== undefined);

  const button = $derived(
    kind === 'shuffle'
      ? { on: shuffle, label: 'Shuffle', icon: glyphs.shuffle }
      : {
          on: repeat !== 'off',
          label: names[repeat],
          icon: repeat === 'one' ? glyphs.repeatOne : glyphs.repeat,
        },
  );

  function run() {
    // Receivers only know how to go on to the next mode.
    if (!queue) void actions.control(kind);
    else void actions.order(stream, kind === 'shuffle' ? { shuffle: !shuffle } : { repeat: after[repeat] });
  }
</script>

{#if useful}
  <span class={{ on: button.on }}>
    <IconButton label={button.label} aria-pressed={button.on} icon={button.icon} onclick={run} />
  </span>
{/if}

<style>
  span {
    display: flex;
    border-radius: 50%;
  }

  .on {
    background: var(--accent);
    color: var(--on-accent);
    box-shadow: var(--chosen);
    --focus: var(--text);
  }
</style>
