<script lang="ts">
  let { size = 24 }: { size?: number } = $props();
</script>

<svg width={size} height={size} viewBox="0 0 24 24" aria-hidden="true">
  <path d="M5 5.5C7 4 17 4 19 5.5c1.6 2.4 1.8 6.6.4 10C18 19 15.2 21 12 21s-6-2-7.4-5.5c-1.4-3.4-1.2-7.6.4-10z" fill="#E8B97A" />
  <path d="M8.3 3.8 3 3.6c-1 2.8-.8 5.8.6 8.2zM15.7 3.8l5.3-.2c1 2.8.8 5.8-.6 8.2z" fill="#6B4F35" />
  <ellipse cx="12" cy="15.3" rx="4.8" ry="4" fill="#2B2320" />
  <circle cx="8.3" cy="10.6" r="1.5" fill="#2B2320" />
  <circle cx="15.7" cy="10.6" r="1.5" fill="#2B2320" />
  <path d="M10.5 13.6h3L12 15.3z" fill="#E8B97A" />
</svg>
