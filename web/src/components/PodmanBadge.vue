<script setup lang="ts">
const DOCS = 'https://docs.miabi.io/getting-started/podman'
</script>

<template>
  <a
    :href="DOCS"
    target="_blank"
    rel="noopener noreferrer"
    class="badge badge-warning podman-badge"
    title="Podman support is experimental and covers a single server, without Swarm. Use Docker Engine for production."
  >experimental</a>
</template>

<style scoped>
.podman-badge { margin-left: 4px; text-decoration: none; }
</style>
