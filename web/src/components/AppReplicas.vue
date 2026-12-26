<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { appApi } from '@/api/apps'
import type { AppReplica } from '@/api/types'

const props = defineProps<{ ws: number; appId: number; canShell: boolean }>()
const emit = defineEmits<{ (e: 'logs', id: number): void; (e: 'shell', id: number): void }>()
const replicas = defineModel<AppReplica[]>({ required: true })

const loaded = ref(false)
let timer: ReturnType<typeof setInterval> | null = null

async function load() {
  const { ws, appId } = props
  try {
    const list = (await appApi.replicas(ws, appId)).data.data ?? []
    if (ws === props.ws && appId === props.appId) replicas.value = list
  } catch {
    // The last known list stays on screen until the next poll.
  } finally {
    loaded.value = true
  }
}

function tone(r: AppReplica): string {
  if (r.desired_state === 'shutdown') return 'badge-neutral'
  if (r.state === 'running') return 'badge-success'
  if (r.state === 'failed' || r.state === 'lost' || r.state === 'unhealthy') return 'badge-danger'
  return r.state === 'stopped' ? 'badge-neutral' : 'badge-warning'
}

onMounted(() => {
  void load()
  timer = setInterval(load, 5000)
})
onBeforeUnmount(() => { if (timer) clearInterval(timer) })
watch(() => [props.ws, props.appId], () => { replicas.value = []; void load() })
</script>

<template>
  <div v-if="loaded && replicas.length" class="card mb-4">
    <div class="card-header"><h2>{{ $t('appDetail.replicas') }}</h2></div>
    <div class="table-wrapper">
      <table>
        <thead>
          <tr>
            <th>#</th>
            <th>{{ $t('appDetail.replica.node') }}</th>
            <th>{{ $t('appDetail.replica.state') }}</th>
            <th>{{ $t('appDetail.replica.release') }}</th>
            <th>{{ $t('appDetail.restarts') }}</th>
            <th>{{ $t('appDetail.replica.reason') }}</th>
            <th></th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="r in replicas" :key="r.id">
            <td>{{ r.slot + 1 }} <span v-if="r.canary" class="badge badge-info">{{ $t('appDetail.replica.canary') }}</span></td>
            <td>{{ r.node_name || '—' }}</td>
            <td><span class="badge badge-dot" :class="tone(r)">{{ r.desired_state === 'shutdown' ? r.desired_state : r.state }}</span></td>
            <td>{{ r.release ? `v${r.release}` : '—' }}</td>
            <td>{{ r.restarts }}</td>
            <td class="cell-sub">{{ r.message || '—' }}</td>
            <td style="text-align: right; white-space: nowrap">
              <button v-if="r.container_id" class="btn-icon btn-icon-muted" :title="$t('appDetail.replica.viewLogs', { n: r.slot + 1 })" :aria-label="$t('appDetail.replica.viewLogs', { n: r.slot + 1 })" @click="emit('logs', r.id)"><span class="mdi mdi-text-box-outline"></span></button>
              <button v-if="canShell && r.state === 'running'" class="btn-icon btn-icon-muted" :title="$t('appDetail.replica.openShell', { n: r.slot + 1 })" :aria-label="$t('appDetail.replica.openShell', { n: r.slot + 1 })" @click="emit('shell', r.id)"><span class="mdi mdi-console-line"></span></button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </div>
</template>
