<script lang="ts">
  // Records or uploads an announcement, step by step. App shows it, so that the Announce button works on every page.
  import { onDestroy } from 'svelte';
  import type { Announcer } from '$lib/announce/announcer.svelte';
  import { preview } from '$lib/announce/preview.svelte';
  import { meterBars } from '$lib/announce/recorder.svelte';
  import { isolated } from '$lib/bidi';
  import { clockTime, spokenTime } from '$lib/format';
  import { house } from '$lib/house.svelte';
  import { router } from '$lib/router.svelte';
  import { toasts } from '$lib/toasts.svelte';
  import Button from '$lib/ui/Button.svelte';
  import Dialog from '$lib/ui/Dialog.svelte';
  import { solids } from '$lib/ui/glyphs';
  import IconButton from '$lib/ui/IconButton.svelte';
  import Slider from '$lib/ui/Slider.svelte';
  import Switch from '$lib/ui/Switch.svelte';
  import ToastList from '$lib/ui/ToastList.svelte';
  import FileButton from './FileButton.svelte';
  import Volume, { usualVolume } from './Volume.svelte';

  let { announcer }: { announcer: Announcer } = $props();
  const { step, recorder, clip } = $derived(announcer);
  const where = $derived(isolated(house.title(announcer.zoneIds)));
  let volume = $state<number>();
  /** Older messages have nothing to do with this announcement. */
  const since = toasts.latest;

  const title = $derived.by(() => {
    if (step === 'silent') return "Can't record";
    if (step === 'failed') return announcer.again ? 'Upload failed' : `Can't use this ${announcer.recorded ? 'recording' : 'file'}`;
    if (announcer.recorded && announcer.quick && where) return `Announce in ${where}`;
    return 'New announcement';
  });
  /** Quiet moments fill the meter before there is enough sound. */
  const bars = $derived([...Array<number>(meterBars - recorder.levels.length).fill(0), ...recorder.levels]);
  const listening = $derived(!!clip && preview.id === clip.id);

  const visit = router.visits;
  $effect(() => {
    if (router.visits !== visit) announcer.close(); // Such as with Back.
  });
  // After the sign-in ended, nobody could stop the recording.
  onDestroy(() => {
    if (['starting', 'recording'].includes(announcer.step)) announcer.close();
  });
</script>

{#snippet cancel(text = 'Cancel')}
  <Button variant="plain" onclick={() => announcer.close()}>{text}</Button>
{/snippet}

<!-- Keyed, because buttons that change under a finger get the second tap of a double tap. -->
{#key step === 'starting' ? 'recording' : step}
  <Dialog open {title} onclose={() => announcer.leave()}>
    {#if step === 'starting' || step === 'recording'}
      <div class={['talk', { pressed: announcer.pressed }]}>
        <div class="meter" aria-hidden="true">
          {#each bars as level, i (i)}<span style:height={`${6 + level * 58}px`}></span>{/each}
        </div>
        <strong class="time" role="timer">{clockTime(recorder.seconds)}</strong>
        <p role="status">
          {#if step === 'starting'}Waiting for the microphone…{:else if announcer.held}Release to send{:else}Recording{/if}
        </p>
      </div>
    {:else if step === 'sending'}
      {const percent = $derived(Math.floor(announcer.progress * 100))}
      <div class="wait">
        <p role="status">{percent < 100 ? 'Uploading…' : 'Preparing…'}</p>
        <progress max="100" value={percent < 100 ? percent : undefined} aria-label="Upload"></progress>
      </div>
    {:else if step === 'review' && clip}
      <div class="listen">
        <IconButton
          label={listening ? 'Stop' : 'Listen here'}
          icon={listening ? solids.stop : solids.play}
          solid
          onclick={() => preview.toggle(clip)}
        />
        <Slider
          label="Position"
          value={listening ? preview.at : 0}
          max={clip.duration}
          step={0.1}
          valueText={spokenTime(listening ? preview.at : 0)}
          onchange={(at) => (listening ? preview.seek(at) : preview.play(clip, at))}
        />
        <span class="length">{clockTime(clip.duration)}</span>
      </div>
      <Switch
        label="Set volume"
        on={volume !== undefined}
        onchange={async (on) => (volume = on ? usualVolume() : undefined)}
      />
      {#if volume !== undefined}<Volume bind:volume />{/if}
      <!-- Only here, because messages would push the other buttons away. -->
      <ToastList {toasts} {since} />
    {:else}
      <p role="alert">{announcer.problem}</p>
    {/if}

    {#snippet actions()}
      {#if step === 'starting'}
        {@render cancel()}
      {:else if step === 'recording'}
        {#if announcer.quick}
          <Button variant="primary" onclick={() => announcer.finish(true)}>Send</Button>
          <Button variant="outline" onclick={() => announcer.finish(false)}>Listen first</Button>
        {:else}
          <Button variant="primary" onclick={() => announcer.finish(false)}>Stop</Button>
        {/if}
        {@render cancel()}
      {:else if step === 'review'}
        <Button variant="primary" onclick={() => announcer.play(volume)}>
          {where ? `Play in ${where}` : 'Play'}
        </Button>
        <Button variant="outline" onclick={() => (announcer.naming = clip)}>Save announcement</Button>
        {#if announcer.recorded}
          <Button onclick={() => announcer.record()}>Record again</Button>
          {@render cancel('Discard')}
        {:else}
          {@render cancel()}
        {/if}
      {:else if step === 'silent'}
        {#if announcer.again}
          <Button variant="primary" onclick={() => announcer.record()}>Try again</Button>
        {/if}
        <FileButton variant={announcer.again ? 'outline' : 'primary'} />
        {@render cancel()}
      {:else if step === 'failed'}
        {#if announcer.again}
          <Button variant="primary" onclick={() => announcer.retry()}>Try again</Button>
        {:else if announcer.recorded}
          <Button variant="primary" onclick={() => announcer.record()}>Record again</Button>
        {:else}
          <FileButton variant="primary" text="Choose file" />
        {/if}
        {@render cancel(announcer.recorded && announcer.again ? 'Discard' : undefined)}
      {:else}
        {@render cancel()}
      {/if}
    {/snippet}
  </Dialog>
{/key}

<style>
  .talk {
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 6px;
    text-align: center;
  }

  /* Browsers show the focus as if someone used the keyboard, because the dialog opens before the press ends. */
  :global(.body):has(> .pressed) {
    outline: none;
  }

  .meter {
    display: flex;
    align-items: center;
    justify-content: center;
    gap: 4px;
    height: 72px;
  }

  .meter span {
    width: 5px;
    border-radius: 3px;
    background: var(--accent);
  }

  .time {
    font-size: 34px;
    line-height: 1.1;
    font-variant-numeric: tabular-nums;
  }

  .wait {
    display: flex;
    flex-direction: column;
    gap: 10px;
    padding: 8px 0 12px;
  }

  progress {
    width: 100%;
    accent-color: var(--accent);
  }

  .listen {
    display: flex;
    align-items: center;
    gap: 6px;
  }

  .listen :global(.icon-button:enabled) {
    background: var(--accent);
    color: var(--on-accent);
  }

  @media (hover: hover) {
    .listen :global(.icon-button:hover:enabled) {
      background: var(--strong);
      color: var(--on-strong);
    }
  }

  .length {
    min-width: 38px;
    text-align: right;
    font-size: var(--size-s);
    font-variant-numeric: tabular-nums;
  }
</style>
