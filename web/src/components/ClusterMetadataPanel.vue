<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from 'vue'
import ConfirmDialog from '@/components/ConfirmDialog.vue'
import { clustersApi, type ClusterMetadataGuard } from '@/api/clusters'
import { useNotificationStore } from '@/stores/notification'
import { isolationBadge } from '@/utils/isolation'

const props = defineProps<{ clusterId: number }>()

const notify = useNotificationStore()
const info = ref<ClusterMetadataGuard | null>(null)
const failed = ref(false)
const busy = ref(false)
const confirming = ref(false)
let timer: ReturnType<typeof setTimeout> | undefined

async function load() {
  try {
    info.value = (await clustersApi.metadataGuard(props.clusterId)).data.data
    failed.value = false
  } catch (e) {
    failed.value = true
    notify.apiError(e)
  }
}

async function apply(on: boolean) {
  confirming.value = false
  busy.value = true
  try {
    await clustersApi.setMetadataGuard(props.clusterId, on)
    notify.success(on ? 'Cloud metadata protection turned on' : 'Cloud metadata protection turned off')
  } catch (e) {
    notify.apiError(e)
  } finally {
    await load()
    busy.value = false
    // A helper loads its rules a few seconds after it starts.
    clearTimeout(timer)
    timer = setTimeout(load, 5000)
  }
}

onMounted(load)
onBeforeUnmount(() => clearTimeout(timer))
</script>

<template>
  <div class="card">
    <div class="card-header">
      <h2>
        Cloud metadata protection
        <span v-if="info" class="badge" :class="info.enabled ? 'badge-success' : ''">{{ info.enabled ? 'On' : 'Off' }}</span>
      </h2>
      <template v-if="info && !info.env_managed">
        <button v-if="info.enabled" class="btn btn-sm btn-secondary" :disabled="busy" @click="apply(false)">Turn off</button>
        <button v-else class="btn btn-sm btn-primary" :disabled="busy" @click="confirming = true">Turn on</button>
      </template>
    </div>
    <div class="card-body">
      <p class="text-muted">
        Stops containers from reading the cloud provider's metadata service (169.254.169.254 and similar), which can hand
        out the server's own credentials. Turn it on for nodes hosted at a cloud provider. DNS keeps working.
      </p>
      <p v-if="info?.env_managed" class="text-muted">
        Set by <code>MIABI_METADATA_GUARD</code> for every cluster. Remove it from the server's environment to choose per cluster.
      </p>
      <p v-if="failed && !info" class="text-muted">Protection status is unavailable.</p>
      <span v-else-if="!info" class="spinner"></span>
    </div>
    <div v-if="info?.enabled && info.nodes.length" class="table-wrapper">
      <table>
        <thead><tr><th>Node</th><th>Protection</th><th>Blocked packets</th></tr></thead>
        <tbody>
          <tr v-for="n in info.nodes" :key="n.id">
            <td><router-link :to="`/admin/nodes/${n.id}`">{{ n.name }}</router-link></td>
            <td>
              <span class="badge" :class="isolationBadge(n).cls">{{ isolationBadge(n).label }}</span>
              <div v-if="n.reason" class="cell-sub">{{ n.reason }}</div>
            </td>
            <td>{{ n.state === 'applied' ? n.dropped.toLocaleString() : '—' }}</td>
          </tr>
        </tbody>
      </table>
    </div>
    <ConfirmDialog
      :open="confirming"
      title="Turn on cloud metadata protection?"
      message="Apps that use the server's cloud identity, such as an instance role, lose access to it and need their own credentials. Each node runs a small helper container and needs nft on the host."
      confirm-label="Turn on"
      cancel-label="Cancel"
      variant="primary"
      :busy="busy"
      @confirm="apply(true)"
      @cancel="confirming = false"
    />
  </div>
</template>
