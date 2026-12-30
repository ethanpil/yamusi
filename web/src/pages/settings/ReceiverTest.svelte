<script lang="ts">
  // Everything about the test comes from the server, so any browser can follow, answer, and stop it.
  import { tick, untrack } from 'svelte';
  import { api, call } from '$lib/api/client';
  import { isolated } from '$lib/bidi';
  import { copyFrom } from '$lib/copy';
  import { downloadText } from '$lib/download';
  import { house } from '$lib/house.svelte';
  import ResumeOffer from '$lib/player/ResumeOffer.svelte';
  import { resource } from '$lib/resource.svelte';
  import { toasts } from '$lib/toasts.svelte';
  import Button from '$lib/ui/Button.svelte';
  import EmptyState from '$lib/ui/EmptyState.svelte';
  import { glyphs } from '$lib/ui/glyphs';
  import Icon from '$lib/ui/Icon.svelte';
  import Loaded from '$lib/ui/Loaded.svelte';
  import PageHeader from '$lib/ui/PageHeader.svelte';
  import Switch from '$lib/ui/Switch.svelte';
  import { drawings } from './glyphs';
  import Section from './Section.svelte';
  import { endDetail, endText, stepText } from './testing';
  import TestResults from './TestResults.svelte';

  const answers = [
    { answer: 'yes', label: 'Yes' },
    { answer: 'no', label: 'No' },
    { answer: 'nobody', label: 'Nobody can listen' },
  ] as const;

  const test = resource(() => call(api.GET('/api/v1/receiver-test')), ['receiver-test']);
  const phase = $derived(test.data?.state);
  const away = $derived(house.receivers.filter((receiver) => !receiver.online));
  const undisturbed = $derived(
    house.receivers.some(({ online, zones }) => online && zones.some((zone) => zone.doNotDisturb)),
  );
  const running = $derived(phase === 'preparing' || phase === 'running' || phase === 'restoring');
  /** Music that this test stopped. */
  const stopped = $derived(
    house.resumable.filter(({ at }) => Date.parse(at) >= Date.parse(test.data?.startedAt ?? '')),
  );

  let listening = $state(true);
  /** Whether someone wants another test, and so no longer sees the last one. */
  let again = $state(false);
  let busy = $state(false);
  /** The question that has an answer, until the server knows. */
  let answered = $state('');
  /** What shows now: the start, the test, or its end. */
  let panel = $state<HTMLElement>();
  let report = $state<HTMLTextAreaElement>();

  $effect(() => {
    if (running) again = false; // Somebody can start it in another browser.
  });

  // The panel no longer stays in view then, so someone who reads the results would miss the end.
  $effect(() => {
    if (running) return () => void tick().then(() => panel?.scrollIntoView({ block: 'nearest' }));
  });

  // Another browser can answer or stop the test while the focus is on a button here, which goes away then.
  $effect.pre(() => {
    void test.data;
    void again;
    if (!untrack(() => panel)?.contains(document.activeElement)) return;
    void tick().then(() => {
      if (document.activeElement === document.body) panel?.focus({ preventScroll: true });
    });
  });

  /** Sends something, and keeps the focus on the page, because the button that sent it goes away. */
  async function send(request: () => Promise<unknown>) {
    try {
      await request();
      await test.load();
      await tick();
      panel?.focus({ preventScroll: true });
    } catch (error) {
      toasts.error(error);
      void test.load();
    }
  }

  async function press(request: () => Promise<unknown>) {
    busy = true;
    await send(request);
    busy = false;
  }

  const start = () => press(() => call(api.POST('/api/v1/receiver-test', { body: { unattended: !listening } })));
  const stop = () => press(() => call(api.DELETE('/api/v1/receiver-test')));

  async function reply(questionId: string, answer: (typeof answers)[number]['answer']) {
    answered = questionId;
    await send(() => call(api.POST('/api/v1/receiver-test/answer', { body: { questionId, answer } })));
    answered = '';
  }

  async function copy() {
    if (!report) return;
    if (await copyFrom(report)) toasts.show('Report copied');
    else toasts.show("Can't copy. The report is selected, so copy it yourself.", { tone: 'error' });
  }
</script>

<PageHeader title="Receiver test" back={{ label: 'Receivers', href: '/settings/receivers' }} />

<Loaded resource={test}>
  {#snippet children(now)}
    {#if !running && (again || phase === 'idle')}
      <div class="intro arriving" tabindex="-1" role="group" aria-label="Receiver test" bind:this={panel}>
        <p>
          Quiet beeps play on each receiver for several minutes. Music stops, and nobody can control the zones.
          Afterward, power, inputs, and volume are restored.
        </p>
        {#if house.receivers.some((receiver) => receiver.online)}
          {#if undisturbed}<p>Do not disturb doesn't stop the beeps.</p>{/if}
          {#if away.length}
            <p>Not tested, because offline: {away.map(({ name }) => isolated(name)).join(', ')}</p>
          {/if}
          <Switch
            label="Ask what I hear"
            detail="Turn off if nobody can listen"
            on={listening}
            onchange={async (on) => (listening = on)}
          />
          <Button variant="primary" {busy} onclick={start}>Start test</Button>
        {:else if house.loaded}
          <EmptyState text="No receivers online" />
        {/if}
      </div>
    {:else}
      <div class={['panel', { running }]} tabindex="-1" role="group" aria-label="Receiver test" bind:this={panel}>
        {#if running}
          <div class="top">
            <p class="step">{stepText(now)}</p>
            {#if phase !== 'restoring'}<Button {busy} onclick={stop}>Stop test</Button>{/if}
          </div>
        {/if}
        <div role="status">
          {#if now.question}
            <h2 class="question">{now.question.text}</h2>
          {:else if !running}
            <h2 class="end">
              <Icon d={now.outcome === 'passed' ? glyphs.check : now.outcome === 'stopped' ? drawings.skipped : glyphs.warning} />
              {endText(now)}
            </h2>
          {/if}
        </div>
        {#if now.question}
          {const { id } = $derived(now.question)}
          <!-- Keyed, so that the second tap of a double tap doesn't answer the next question. -->
          {#key id}
            <div class="buttons arriving">
              {#each answers as { answer, label } (answer)}
                <Button
                  variant={answer === 'nobody' ? 'quiet' : 'primary'}
                  busy={answered === id}
                  onclick={() => reply(id, answer)}>{label}</Button
                >
              {/each}
            </div>
          {/key}
        {:else if !running}
          {#if now.problem}<p>{now.problem}</p>{/if}
          <p class="muted">{endDetail(now)}</p>
          <div class="buttons arriving">
            {#if now.report}
              <Button variant="primary" onclick={copy}>Copy report</Button>
              <Button onclick={() => downloadText(now.report ?? '', 'yamusi-receiver-test.txt')}>
                Download report
              </Button>
            {/if}
            <Button onclick={() => (again = true)}>Test again</Button>
          </div>
        {/if}
      </div>
      {#if !running && stopped.length}
        <Section>
          {#each stopped as item (item.id)}<ResumeOffer {item} />{/each}
        </Section>
      {/if}
      <TestResults results={now.results} />
      {#if now.report && !running}
        <Section title="Report">
          <p class="muted">Has no names, addresses, or IDs</p>
          <textarea readonly rows="12" aria-label="Report" value={now.report} bind:this={report}></textarea>
        </Section>
      {/if}
    {/if}
  {/snippet}
</Loaded>

<style>
  .intro {
    max-width: 560px;
  }

  .intro > p + p {
    margin-top: 10px;
  }

  .intro > :global(label) {
    margin: 14px 0 18px;
  }

  .panel {
    max-width: 720px;
    margin-bottom: 28px;
    padding: 14px;
    border-radius: var(--radius);
    background: var(--raised);
  }

  .intro:focus,
  .panel:focus {
    outline: none;
  }

  /* Stop and the answers stay in reach while the results grow. */
  .running {
    position: sticky;
    top: -24px; /* The padding of the page, where the results would show above it. */
    z-index: 1;
  }

  @media (max-width: 999px) {
    .running {
      top: -20px;
    }
  }

  .panel :global(.quiet) {
    background: var(--panel);
  }

  .top {
    display: flex;
    align-items: center;
    gap: 14px;
    min-height: var(--tap);
  }

  .top > :global(.button) {
    flex: none;
  }

  .step {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }

  .question {
    margin-top: 12px;
    overflow-wrap: anywhere;
  }

  .end {
    display: flex;
    align-items: center;
    gap: 8px;
    margin-bottom: 4px;
  }

  .buttons {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    margin-top: 14px;
  }

  textarea {
    width: 100%;
    padding: 12px 14px;
    border: 2px solid var(--line);
    border-radius: var(--radius);
    background: var(--card);
    font: 13px/1.5 ui-monospace, monospace;
    resize: vertical;
  }
</style>
