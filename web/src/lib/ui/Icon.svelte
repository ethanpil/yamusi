<script lang="ts">
  interface Props {
    /** An SVG path in a 24 by 24 box. */
    d: string;
    size?: number;
    stroke?: number;
  }

  let { d, size = 24, stroke = 1.8 }: Props = $props();
</script>

<svg
  aria-hidden="true"
  width={size}
  height={size}
  viewBox="0 0 24 24"
  fill="none"
  stroke="currentColor"
  stroke-width={stroke}
  stroke-linecap="round"
  stroke-linejoin="round"><path {d} /></svg
>
