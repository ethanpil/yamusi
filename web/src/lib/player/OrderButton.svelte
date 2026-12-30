<script lang="ts">
  // Shuffle or Repeat, filled while it is on.
  import { actions } from '$lib/actions.svelte';
  import type { Stream } from '$lib/api/types';
  import { glyphs } from '$lib/ui/glyphs';
  import IconButton from '$lib/ui/IconButton.svelte';

  type Queue = NonNullable<Stream['queue']>;

  interface Props {
    kind: 'shuffle' | 'repeat';
    stream: Stream;
    queue: Queue;
  }

  let { kind, stream, queue }: Props = $props();

  const after = { off: 'all', all: 'one', one: 'off' } as const;
  const names = { off: 'Repeat', all: 'Repeat all', one: 'Repeat one' } as const;
  const button = $derived(
    kind === 'shuffle'
      ? {
          on: queue.shuffle,
          label: 'Shuffle',
          icon: glyphs.shuffle,
          run: () => actions.order(stream, { shuffle: !queue.shuffle }),
        }
      : {
          on: queue.repeat !== 'off',
          label: names[queue.repeat],
          icon: queue.repeat === 'one' ? glyphs.repeatOne : glyphs.repeat,
          run: () => actions.order(stream, { repeat: after[queue.repeat] }),
        },
  );
</script>

<span class={{ on: button.on }}>
  <IconButton label={button.label} aria-pressed={button.on} icon={button.icon} onclick={button.run} />
</span>

<style>
  span {
    display: flex;
    border-radius: 50%;
  }

  .on {
    background: var(--accent);
    color: var(--on-accent);
    --focus: var(--text);
  }
</style>
