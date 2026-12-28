<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import ConfirmDialog from '@/components/ConfirmDialog.vue'
import { nodesApi, type ProxyIsolation } from '@/api/nodes'
import { useNotificationStore } from '@/stores/notification'

const props = defineProps<{ nodeId: number }>()

const notify = useNotificationStore()
const info = ref<ProxyIsolation | null>(null)
const busy = ref(false)
const confirming = ref(false)
let timer: ReturnType<typeof setTimeout> | undefined

const badge = computed(() => {
  switch (info.value?.state) {
    case 'applied': return { cls: 'badge-success', label: 'On' }
    case 'off': return { cls: '', label: 'Off' }
    case undefined: return { cls: '', label: '…' }
    default: return { cls: 'badge-warning', label: 'On, not applied' }
  }
})
const blocked = computed(() => !!info.value && !info.value.enabled && info.value.blockers.length > 0)

async function load() {
  try {
    info.value = (await nodesApi.proxyIsolation(props.nodeId)).data.data
  } catch {
    info.value = null
  }
}

async function apply(enabled: boolean) {
  confirming.value = false
  busy.value = true
  try {
    info.value = (await nodesApi.setProxyIsolation(props.nodeId, enabled)).data.data
    notify.success(enabled ? 'Tenant isolation turned on' : 'Tenant isolation turned off')
    // The helper reports a few seconds after it starts.
    if (enabled) timer = setTimeout(load, 5000)
  } catch (e) {
    notify.apiError(e)
    await load()
  } finally {
    busy.value = false
  }
}

onMounted(load)
onBeforeUnmount(() => clearTimeout(timer))
</script>

<template>
  <div v-if="info" class="card">
    <div class="card-header">
      <h2>Tenant isolation <span class="badge" :class="badge.cls">{{ badge.label }}</span></h2>
      <button v-if="info.enabled" class="btn btn-sm btn-secondary" :disabled="busy" @click="apply(false)">Turn off</button>
      <button v-else class="btn btn-sm btn-primary" :disabled="busy || blocked" @click="confirming = true">Turn on</button>
    </div>
    <div class="card-body">
      <p class="text-muted">
        Stops apps on this node from reaching each other directly over the shared proxy network. The gateway still
        reaches every app. Apps running as Swarm services are not covered.
      </p>
      <p v-if="info.enabled && info.reason" class="isolation-reason">
        <span class="mdi mdi-alert-circle-outline"></span> {{ info.reason }}
      </p>
      <p v-if="info.state === 'applied'" class="text-muted">{{ info.dropped.toLocaleString() }} packets blocked since the rules were loaded.</p>
      <template v-if="info.blockers.length">
        <p class="isolation-reason">
          <span class="mdi mdi-alert-circle-outline"></span>
          {{ info.enabled ? 'These workloads need a change:' : 'Change these workloads before turning it on:' }}
        </p>
        <ul class="isolation-blockers">
          <li v-for="b in info.blockers" :key="b.kind + b.id">
            <strong>{{ b.workspace }}/{{ b.name }}</strong> ({{ b.kind }}) {{ b.reason }}
          </li>
        </ul>
      </template>
    </div>
    <ConfirmDialog
      :open="confirming"
      title="Turn on tenant isolation?"
      message="Apps on this node that call each other over the shared proxy network stop working; they must use their workspace network or their public URL. Apps with a route can no longer hold NET_RAW or NET_ADMIN. This runs a privileged helper container on the node and needs nft on the host."
      confirm-label="Turn on"
      cancel-label="Cancel"
      variant="primary"
      @confirm="apply(true)"
      @cancel="confirming = false"
    />
  </div>
</template>

<style scoped>
.isolation-reason { color: var(--warning-600, #b45309); }
.isolation-blockers { margin: 0; padding-left: 1.25rem; }
</style>
