<script lang="ts">
  import { ApiError, api, call } from '$lib/api/client';
  import { questions } from '$lib/questions.svelte';
  import { session } from '$lib/session.svelte';
  import { toasts } from '$lib/toasts.svelte';
  import Button from '$lib/ui/Button.svelte';
  import PageHeader from '$lib/ui/PageHeader.svelte';
  import Field from './Field.svelte';

  const least = 8;

  let current = $state('');
  let next = $state('');
  let visible = $state(false);
  let currentProblem = $state('');
  let nextProblem = $state('');
  let busy = $state(false);
  let currentField = $state<HTMLInputElement>();
  let nextField = $state<HTMLInputElement>();

  const type = $derived(visible ? 'text' : 'password');

  function checkCurrent(): boolean {
    if (!session.passwordSet || current) return true;
    currentProblem = 'Enter your current password.';
    currentField?.focus();
    return false;
  }

  async function save(event: SubmitEvent) {
    event.preventDefault();
    if (busy || !checkCurrent()) return;
    if (next.length < least) {
      nextProblem = `Password must be at least ${least} characters.`;
      nextField?.focus();
      return;
    }
    const text = session.passwordSet ? 'Password changed' : 'Password set';
    const body = { new: next, current: session.passwordSet ? current : undefined };
    await send(() => call(api.PUT('/api/v1/password', { body })), text);
  }

  async function remove() {
    if (busy || !checkCurrent()) return;
    const answer = await questions.ask({
      title: 'Remove the password?',
      body: 'Everyone on your network can then use yamusi.',
      options: [{ id: 'remove', label: 'Remove password' }],
    });
    if (!answer) return;
    await send(
      () => call(api.POST('/api/v1/password/remove', { body: { current } })),
      'Password removed',
    );
  }

  async function send(request: () => Promise<unknown>, done: string) {
    busy = true;
    try {
      await request();
      current = '';
      next = '';
      visible = false;
      toasts.show(done);
      await session.refresh();
    } catch (error) {
      const wrong = error instanceof ApiError && error.status === 403 && session.passwordSet;
      if (wrong) {
        currentProblem = error.message;
        currentField?.focus();
        currentField?.select();
      } else {
        nextProblem = (error as Error).message;
      }
    } finally {
      busy = false;
    }
  }
</script>

<PageHeader title="Password" back={{ label: 'Settings', href: '/settings' }} />

<form onsubmit={save} novalidate>
  <!-- Password managers want a name to save the password under. -->
  <input type="text" name="username" autocomplete="username" value="yamusi" readonly hidden />
  {#if session.passwordSet}
    <Field
      label="Current password"
      {type}
      autocomplete="current-password"
      maxlength={1000}
      problem={currentProblem}
      bind:value={current}
      bind:element={currentField}
      oninput={() => (currentProblem = '')}
    />
  {/if}
  <Field
    label="New password"
    {type}
    autocomplete="new-password"
    maxlength={72}
    problem={nextProblem}
    bind:value={next}
    bind:element={nextField}
    oninput={() => (nextProblem = '')}
  />
  <label><input type="checkbox" bind:checked={visible} /> Show password</label>
  <div class="buttons">
    <Button variant="primary" type="submit" {busy}>
      {session.passwordSet ? 'Change password' : 'Set password'}
    </Button>
    {#if session.passwordSet}
      <Button variant="danger" onclick={remove}>Remove password</Button>
    {/if}
  </div>
</form>

<style>
  form {
    display: flex;
    flex-direction: column;
    gap: 14px;
    max-width: 400px;
  }

  label {
    display: flex;
    align-items: center;
    gap: 10px;
    min-height: var(--tap);
  }

  label input {
    width: 20px;
    height: 20px;
    margin: 0;
  }

  .buttons {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
</style>
