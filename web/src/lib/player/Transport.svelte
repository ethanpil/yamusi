<script lang="ts">
  // Previous, play or pause, and next, for the selected zones.
  import { isolated } from '$lib/bidi';
  import { actions } from '$lib/actions.svelte';
  import { player } from '$lib/player.svelte';
  import { selection } from '$lib/selection.svelte';
  import { solids } from '$lib/ui/glyphs';
  import IconButton from '$lib/ui/IconButton.svelte';
  import { now } from './now.svelte';

  interface Props {
    large?: boolean;
    /** Leaves out Previous where there is little room. */
    short?: boolean;
  }

  let { large = false, short = false }: Props = $props();

  const canSkip = $derived(player.streams.some((stream) => stream.canSkip));
  // A tuner has no songs, but receivers go through its presets.
  const what = $derived(player.stream?.tuner ? ' preset' : '');
  const canPause = $derived(player.streams.some((stream) => stream.canPause));
  // Inputs such as HDMI can't pause, only stop.
  const main = $derived(
    !player.playing
      ? { word: 'Play', icon: solids.play, run: () => actions.toggle() }
      : canPause
        ? { word: 'Pause', icon: solids.pause, run: () => actions.toggle() }
        : { word: 'Stop', icon: solids.stop, run: () => actions.stop() },
  );
  const useless = $derived(now.starting || (!player.streams.length && !player.resumable));
</script>

<div class={['transport', { large }]}>
  {#if !short}
    <IconButton
      label={`Previous${what}`}
      icon={solids.previous}
      solid
      size={large ? 28 : 22}
      disabled={!canSkip}
      onclick={actions.previous}
    />
  {/if}
  <span class="main">
    <IconButton
      label={`${main.word} ${isolated(selection.title)}`}
      icon={main.icon}
      solid
      size={large ? 30 : 22}
      disabled={useless}
      onclick={main.run}
    />
  </span>
  <IconButton
    label={`Next${what}`}
    icon={solids.next}
    solid
    size={large ? 28 : 22}
    disabled={!canSkip}
    onclick={actions.next}
  />
</div>

<style>
  .transport {
    flex: none;
    display: flex;
    align-items: center;
    gap: 4px;
  }

  .main {
    display: flex;
  }

  .main :global(button) {
    width: 48px;
    height: 48px;
    background: var(--knob);
    color: var(--on-knob);
  }

  @media (hover: hover) {
    .main :global(button:hover:enabled) {
      background: color-mix(in srgb, var(--knob) 85%, var(--on-knob));
    }
  }

  .large {
    gap: 18px;
  }

  .large :global(button) {
    width: 56px;
    height: 56px;
  }

  .large .main :global(button) {
    width: 72px;
    height: 72px;
  }
</style>
