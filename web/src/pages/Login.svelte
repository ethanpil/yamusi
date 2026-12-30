<script lang="ts">
  import { ApiError } from '$lib/api/client';
  import { session } from '$lib/session.svelte';
  import Button from '$lib/ui/Button.svelte';

  let password = $state('');
  let problem = $state('');
  let busy = $state(false);
  let field = $state<HTMLInputElement>();

  async function submit(event: SubmitEvent) {
    event.preventDefault();
    if (busy) return;
    busy = true;
    problem = '';
    try {
      await session.login(password);
    } catch (error) {
      const wrong = error instanceof ApiError && error.status === 401;
      problem = wrong ? "Wrong password. Try again." : (error as Error).message;
      field?.focus();
      field?.select();
    } finally {
      busy = false;
    }
  }
</script>

<svelte:head><title>Yamusi</title></svelte:head>

<main>
  <form onsubmit={submit}>
    <img src="/icon.svg" alt="" width="72" height="72" />
    <h1>yamusi</h1>
    <!-- There are no accounts. Password managers want a name to save the password under. -->
    <input type="text" name="username" autocomplete="username" value="yamusi" readonly hidden />
    <label for="password">Password</label>
    <!-- svelte-ignore a11y_autofocus (the page has one field, and it's the reason to be here) -->
    <input
      id="password"
      type="password"
      autocomplete="current-password"
      required
      autofocus
      aria-invalid={problem ? true : undefined}
      aria-describedby="problem"
      bind:value={password}
      bind:this={field}
    />
    <p id="problem" role="alert">{problem}</p>
    <Button type="submit" variant="primary" {busy}>Sign in</Button>
  </form>
</main>

<style>
  main {
    display: grid;
    place-items: center;
    min-height: 100dvh;
    padding: 24px 16px;
  }

  form {
    display: flex;
    flex-direction: column;
    gap: 8px;
    width: 100%;
    max-width: 320px;
  }

  img {
    margin-left: -8px; /* The picture has an empty edge. */
  }

  h1 {
    margin-bottom: 14px;
  }

  label {
    font-weight: var(--bold);
  }

  input {
    min-height: 48px;
    padding: 0 14px;
    border: 2px solid var(--line);
    border-radius: var(--radius);
    background: var(--card);
  }

  [role='alert'] {
    min-height: 1.4em;
    color: var(--danger);
  }
</style>
