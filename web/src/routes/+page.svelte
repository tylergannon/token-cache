<script lang="ts">
  import { inspectCache } from "./cache.remote";
  let status = $state("");
</script>

<svelte:head><title>Token Cache</title></svelte:head>
<main>
  <h1>Token Cache</h1>
  <p>Open the macOS app to manage your local topic caches.</p>
  <button
    onclick={async () => {
      try {
        const response = JSON.parse(await inspectCache(""));
        status = response.problem || "Local cache store is available.";
      } catch {
        status = "Local cache store is unavailable.";
      }
    }}
  >
    Check local store
  </button>
  <p role="status">{status}</p>
</main>
