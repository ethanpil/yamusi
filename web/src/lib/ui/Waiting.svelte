<script lang="ts">
  // Says that something loads, but only if it takes a while. Most things are here at once.
  const patienceMs = 800;
  let shown = $state(false);
  $effect(() => {
    const timer = setTimeout(() => (shown = true), patienceMs);
    return () => clearTimeout(timer);
  });
</script>

<p class="muted" role="status">{shown ? 'Loading…' : ''}</p>
