import { computed, ref, watch, type Ref } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { sortItems, type SortValue } from '@/utils/listSort'

export interface ListSortOptions<T> {
  // Names the list in localStorage, e.g. "apps".
  list: string
  columns: Record<string, (item: T) => SortValue>
  defaultSort: string
  defaultDesc?: boolean
  // Columns whose first click sorts descending, such as dates, where newest first is what people want.
  descFirst?: string[]
  pinned?: (item: T) => boolean
  tiebreak?: (item: T) => string
}

interface SortState {
  key: string
  desc: boolean
}

function storageKey(list: string): string {
  return `miabi.sort.${list}`
}

function readStored(list: string): Partial<SortState> {
  try {
    return JSON.parse(localStorage.getItem(storageKey(list)) ?? '{}') as Partial<SortState>
  } catch {
    return {}
  }
}

function one(v: unknown): string {
  return String((Array.isArray(v) ? v[0] : v) ?? '')
}

// The URL wins so a sorted view can be shared; otherwise this browser's last choice for the list, then the default.
export function useListSort<T>(items: Ref<readonly T[]>, opts: ListSortOptions<T>) {
  const route = useRoute()
  const router = useRouter()
  const valid = (key?: string): key is string => !!key && key in opts.columns
  const defaults: SortState = { key: opts.defaultSort, desc: opts.defaultDesc ?? false }

  function initial(): SortState {
    const q = one(route.query.sort)
    if (valid(q)) return { key: q, desc: one(route.query.dir) === 'desc' }
    const stored = readStored(opts.list)
    if (valid(stored.key)) return { key: stored.key, desc: stored.desc === true }
    return { ...defaults }
  }

  const state = ref<SortState>(initial())

  watch(state, (s) => {
    try {
      localStorage.setItem(storageKey(opts.list), JSON.stringify(s))
    } catch {
      // Private mode or a full quota: the sort still works for this visit.
    }
    const query = { ...route.query }
    const isDefault = s.key === defaults.key && s.desc === defaults.desc
    if (isDefault) {
      delete query.sort
      delete query.dir
    } else {
      query.sort = s.key
      query.dir = s.desc ? 'desc' : 'asc'
    }
    void router.replace({ query })
  }, { deep: true })

  const sorted = computed(() => {
    const value = opts.columns[state.value.key] ?? opts.columns[opts.defaultSort]
    return sortItems(items.value, value, state.value.desc, { pinned: opts.pinned, tiebreak: opts.tiebreak })
  })

  function sortBy(key: string) {
    if (state.value.key === key) state.value = { key, desc: !state.value.desc }
    else state.value = { key, desc: opts.descFirst?.includes(key) ?? false }
  }

  function sortIcon(key: string): string {
    if (state.value.key !== key) return 'mdi-unfold-more-horizontal'
    return state.value.desc ? 'mdi-chevron-down' : 'mdi-chevron-up'
  }

  function ariaSort(key: string): 'ascending' | 'descending' | 'none' {
    if (state.value.key !== key) return 'none'
    return state.value.desc ? 'descending' : 'ascending'
  }

  return { state, sorted, sortBy, sortIcon, ariaSort }
}

export type ListSorter = ReturnType<typeof useListSort>
