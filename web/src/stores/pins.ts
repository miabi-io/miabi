import { defineStore } from 'pinia'
import { computed, ref } from 'vue'
import { pinApi, type Pin, type PinKind } from '@/api/pins'

export const MAX_PINS = 10

// One request per workspace, shared by every list, so pinning shows everywhere without reloading pages.
export const usePinStore = defineStore('pins', () => {
  const workspaceId = ref<number | null>(null)
  const pins = ref<Pin[]>([])
  let inflight: Promise<void> | null = null

  function key(kind: PinKind, id: number): string {
    return `${kind}:${id}`
  }
  const set = ref(new Set<string>())

  function rebuild() {
    set.value = new Set(pins.value.map((p) => key(p.kind, p.resource_id)))
  }

  async function load(ws: number | null, force = false): Promise<void> {
    if (!ws) {
      workspaceId.value = null
      pins.value = []
      rebuild()
      return
    }
    if (ws === workspaceId.value && !force) return inflight ?? undefined
    workspaceId.value = ws
    inflight = pinApi.list(ws)
      .then((res) => {
        if (workspaceId.value === ws) {
          pins.value = res.data.data ?? []
          rebuild()
        }
      })
      .catch(() => {
        pins.value = []
        rebuild()
      })
      .finally(() => { inflight = null })
    return inflight
  }

  function isPinned(kind: PinKind, id: number): boolean {
    return set.value.has(key(kind, id))
  }

  async function toggle(kind: PinKind, id: number, name = ''): Promise<void> {
    const ws = workspaceId.value
    if (!ws) return
    const was = isPinned(kind, id)
    if (was) pins.value = pins.value.filter((p) => !(p.kind === kind && p.resource_id === id))
    else pins.value = [...pins.value, { kind, resource_id: id, created_at: new Date().toISOString(), name }]
    rebuild()
    try {
      if (was) await pinApi.unpin(ws, kind, id)
      else await pinApi.pin(ws, kind, id)
    } catch (e) {
      await load(ws, true)
      throw e
    }
  }

  const full = computed(() => pins.value.length >= MAX_PINS)

  return { pins, full, load, isPinned, toggle }
})
