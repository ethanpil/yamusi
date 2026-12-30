<script lang="ts">
  // What happened while nobody looked, and music that can go on. For the start page.
  import { actions } from '$lib/actions.svelte';
  import { house } from '$lib/house.svelte';
  import { glyphs } from '$lib/ui/glyphs';
  import Icon from '$lib/ui/Icon.svelte';
  import IconButton from '$lib/ui/IconButton.svelte';
  import ResumeOffer from './ResumeOffer.svelte';
</script>

{#if house.notices.length || house.resumable.length}
  <ul aria-label="Messages">
    {#each house.notices as notice (notice.id)}
      <li class="notice">
        <Icon d={glyphs.warning} size={22} />
        <span id={`notice-${notice.id}`}>{notice.text}</span>
        <IconButton
          label="Dismiss"
          aria-describedby={`notice-${notice.id}`}
          icon={glyphs.close}
          size={18}
          onclick={() => actions.dismissNotice(notice.id)}
        />
      </li>
    {/each}
    {#each house.resumable as item (item.id)}
      <li><ResumeOffer {item} /></li>
    {/each}
  </ul>
{/if}

<style>
  ul {
    display: flex;
    flex-direction: column;
    gap: 8px;
    margin: 0 0 24px;
    padding: 0;
    list-style: none;
  }

  .notice {
    display: flex;
    align-items: center;
    gap: 12px;
    min-height: 56px;
    padding: 6px 4px 6px 14px;
    border-radius: var(--radius);
    background: var(--card);
  }

  .notice :global(svg) {
    flex: none;
  }

  .notice span {
    flex: 1;
    min-width: 0;
    overflow-wrap: anywhere;
  }
</style>
