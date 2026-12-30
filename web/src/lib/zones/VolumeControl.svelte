<script lang="ts">
  // Mute, slider, and number, for one zone or for the whole selection.
  import { isolated } from '$lib/bidi';
  import { actions } from '$lib/actions.svelte';
  import { glyphs } from '$lib/ui/glyphs';
  import IconButton from '$lib/ui/IconButton.svelte';
  import Slider from '$lib/ui/Slider.svelte';

  interface Props {
    /** Whose volume it is, for the names of the controls. */
    name: string;
    zoneIds: string[];
    /** The zones among them that can be muted. */
    mutable: string[];
    /** Null if it can't be changed, such as while the zone is off. */
    volume: number | null;
    muted: boolean;
  }

  let { name, zoneIds, mutable, volume, muted }: Props = $props();
</script>

<div>
  <IconButton
    label={`${muted ? 'Unmute' : 'Mute'} ${isolated(name)}`}
    icon={muted ? glyphs.mute : glyphs.volume}
    size={20}
    disabled={!mutable.length}
    onclick={() => actions.mute(!muted, mutable)}
  />
  <!-- A list of one: other zones get a slider of their own. So a drag that goes on while the selection
       changes can't set the volume of the new zones. -->
  {#each [zoneIds] as ids (ids.join())}
    <Slider
      label={`Volume of ${isolated(name)}`}
      value={volume ?? 0}
      disabled={volume === null}
      oninput={(value) => actions.volume(ids, value)}
      onchange={(value) => actions.volume(ids, value)}
    />
  {/each}
  <output>{volume ?? '–'}</output>
</div>

<style>
  div {
    flex: 1;
    display: flex;
    align-items: center;
    min-width: 0;
  }

  output {
    width: 34px;
    text-align: right;
    font-size: var(--size-s);
    font-variant-numeric: tabular-nums;
  }
</style>
