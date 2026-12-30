<script lang="ts">
  import { session } from '$lib/session.svelte';
  import { theme, type ThemeChoice } from '$lib/theme.svelte';
  import { toasts } from '$lib/toasts.svelte';
  import Button from '$lib/ui/Button.svelte';

  const choices: { id: ThemeChoice; label: string }[] = [
    { id: 'system', label: 'Automatic' },
    { id: 'dark', label: 'Dark' },
    { id: 'light', label: 'Light' },
  ];

  async function logout() {
    try {
      await session.logout();
    } catch (error) {
      toasts.error(error);
    }
  }
</script>

<h1>Settings</h1>

<fieldset>
  <legend>Appearance</legend>
  {#each choices as choice (choice.id)}
    <label>
      <input
        type="radio"
        name="theme"
        checked={theme.choice === choice.id}
        onchange={() => theme.set(choice.id)}
      />
      {choice.label}
    </label>
  {/each}
</fieldset>

{#if session.passwordSet}
  <Button onclick={logout}>Sign out</Button>
{/if}

<p class="muted">Yamusi {session.version}</p>

<style>
  fieldset {
    margin: 18px 0;
    padding: 0;
    border: 0;
  }

  legend {
    padding: 0;
    font-size: var(--size-l);
    font-weight: var(--bold);
  }

  label {
    display: flex;
    align-items: center;
    gap: 10px;
    min-height: var(--tap);
  }

  input {
    width: 20px;
    height: 20px;
    margin: 0;
  }

  p {
    margin-top: 18px;
    font-size: var(--size-s);
  }
</style>
