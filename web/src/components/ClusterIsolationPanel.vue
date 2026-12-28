<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import ConfirmDialog from '@/components/ConfirmDialog.vue'
import { clustersApi, type ClusterProxyIsolation } from '@/api/clusters'
import { nodesApi } from '@/api/nodes'
import { useNotificationStore } from '@/stores/notification'
import { isolationBadge } from '@/utils/isolation'

const props = defineProps<{ clusterId: number }>()

const notify = useNotificationStore()
const info = ref<ClusterProxyIsolation | null>(null)
const failed = ref(false)
const busy = ref(false)
const confirming = ref<'on' | 'off' | null>(null)
let timer: ReturnType<typeof setTimeout> | undefined

const applied = computed(() => info.value?.nodes.filter((n) => n.state === 'applied').length ?? 0)

async function load() {
  try {
    info.value = (await clustersApi.proxyIsolation(props.clusterId)).data.data
    failed.value = false
  } catch (e) {
    failed.value = true
    notify.apiError(e)
  }
}

async function run(change: () => Promise<unknown>, message: string) {
  confirming.value = null
  busy.value = true
  try {
    await change()
    notify.success(message)
  } catch (e) {
    notify.apiError(e)
  } finally {
    await load()
    busy.value = false
    // A helper reports a few seconds after it starts.
    clearTimeout(timer)
    timer = setTimeout(load, 5000)
  }
}

const setCluster = (on: boolean) =>
  run(() => clustersApi.setProxyIsolation(props.clusterId, on), on ? 'Tenant isolation turned on for the cluster' : 'Tenant isolation turned off for the cluster')
const setNode = (id: number, on: boolean) =>
  run(() => nodesApi.setProxyIsolation(id, on), on ? 'Tenant isolation turned on' : 'Tenant isolation turned off')

onMounted(load)
onBeforeUnmount(() => clearTimeout(timer))
</script>

<template>
  <div class="card">
    <div class="card-header">
      <h2>
        Tenant isolation
        <span v-if="info" class="badge" :class="info.enabled ? 'badge-success' : ''">{{ info.enabled ? 'On for all nodes' : 'Not enforced' }}</span>
      </h2>
      <template v-if="info">
        <button v-if="info.enabled" class="btn btn-sm btn-secondary" :disabled="busy" @click="confirming = 'off'">Turn off</button>
        <button v-else class="btn btn-sm btn-primary" :disabled="busy" @click="confirming = 'on'">Turn on for all nodes</button>
      </template>
    </div>
    <div class="card-body">
      <p class="text-muted">
        Stops apps from reaching each other directly over a node's shared proxy network. The gateway still reaches every
        app. Turned on for the cluster, it also covers nodes that join later.
      </p>
      <div v-if="info?.shared_overlay" class="isolation-gap">
        <strong>Only partly effective on Docker Swarm.</strong> Every app with a route, container or service, also joins
        the shared ingress overlay network, which isolation does not filter. Apps can still reach each other there.
      </div>
      <p v-if="failed && !info" class="text-muted">Isolation status is unavailable.</p>
      <span v-else-if="!info" class="spinner"></span>
      <p v-else class="text-muted">{{ applied }} of {{ info.nodes.length }} nodes isolated.</p>
    </div>
    <div v-if="info?.nodes.length" class="table-wrapper">
      <table>
        <thead><tr><th>Node</th><th>Isolation</th><th>Blocked packets</th><th></th></tr></thead>
        <tbody>
          <tr v-for="n in info.nodes" :key="n.id">
            <td><router-link :to="`/admin/nodes/${n.id}`">{{ n.name }}</router-link></td>
            <td>
              <span class="badge" :class="isolationBadge(n).cls">{{ isolationBadge(n).label }}</span>
              <div v-if="n.reason" class="cell-sub isolation-note">{{ n.reason }}</div>
              <div v-for="b in n.blockers" :key="b.kind + b.id" class="cell-sub isolation-note">
                <strong>{{ b.workspace }}/{{ b.name }}</strong> ({{ b.kind }}) {{ b.reason }}
              </div>
            </td>
            <td>{{ n.state === 'applied' ? n.dropped.toLocaleString() : '—' }}</td>
            <td class="isolation-action">
              <template v-if="!info.enabled">
                <button v-if="n.enabled" class="btn btn-sm btn-secondary" :disabled="busy" @click="setNode(n.id, false)">Turn off</button>
                <button v-else class="btn btn-sm btn-secondary" :disabled="busy || n.blockers.length > 0" @click="setNode(n.id, true)">Turn on</button>
              </template>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
    <ConfirmDialog
      :open="confirming === 'on'"
      title="Turn on tenant isolation for every node?"
      message="Apps that call each other over the shared proxy network stop working; they must use their workspace network or their public URL. Apps with a route can no longer hold NET_RAW or NET_ADMIN. Each node runs a privileged helper container and needs nft on the host. A node with a workload in the way stays pending until it is changed."
      confirm-label="Turn on"
      cancel-label="Cancel"
      variant="primary"
      :busy="busy"
      @confirm="setCluster(true)"
      @cancel="confirming = null"
    />
    <ConfirmDialog
      :open="confirming === 'off'"
      title="Turn off tenant isolation for every node?"
      message="Routed apps on the same node can reach each other directly again. This includes nodes that were turned on one by one."
      confirm-label="Turn off"
      cancel-label="Cancel"
      variant="danger"
      :busy="busy"
      @confirm="setCluster(false)"
      @cancel="confirming = null"
    />
  </div>
</template>

<style scoped>
.isolation-gap { padding: 10px 12px; margin: 12px 0; border: 1px solid var(--warning-600, #d97706); border-radius: 8px; font-size: 13px; }
.isolation-action { text-align: right; }
.isolation-note { max-width: none; overflow: visible; white-space: normal; }
</style>
