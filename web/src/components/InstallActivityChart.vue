<script setup lang="ts">
import { computed, ref } from 'vue'
import type { DayPoint } from '@/api/adminMarketplace'
import { bucketActivity, niceMax, type ActivityBucket } from '@/utils/installActivity'

const props = defineProps<{ daily: DayPoint[] }>()

const W = 640
const H = 170
const PAD = { top: 8, right: 4, bottom: 22, left: 32 }
const plotW = W - PAD.left - PAD.right
const plotH = H - PAD.top - PAD.bottom

const showTable = ref(false)
const hover = ref<number | null>(null)

const buckets = computed(() => bucketActivity(props.daily))
const weekly = computed(() => buckets.value.some(b => b.start !== b.end))
const top = computed(() => niceMax(Math.max(0, ...buckets.value.map(b => Math.max(b.installs, b.uninstalls)))))
const slot = computed(() => plotW / Math.max(1, buckets.value.length))
const barW = computed(() => Math.min(14, Math.max(1.5, (slot.value - 6) / 2)))
const totals = computed(() => buckets.value.reduce((t, b) => ({ installs: t.installs + b.installs, uninstalls: t.uninstalls + b.uninstalls }), { installs: 0, uninstalls: 0 }))

function y(v: number) {
  return PAD.top + plotH - (v / top.value) * plotH
}

function bar(x: number, v: number): string {
  if (v <= 0) return ''
  const w = barW.value
  const h = Math.max(2, (v / top.value) * plotH)
  const r = Math.min(4, w / 2, h)
  const base = PAD.top + plotH
  const t = base - h
  return `M${x},${base}V${t + r}Q${x},${t} ${x + r},${t}H${x + w - r}Q${x + w},${t} ${x + w},${t + r}V${base}Z`
}

function x0(i: number) {
  return PAD.left + i * slot.value + (slot.value - (barW.value * 2 + 2)) / 2
}

// Buckets are UTC days; formatting them in local time would shift them by one west of UTC.
function day(iso: string, year = true) {
  return new Date(`${iso}T00:00:00Z`).toLocaleDateString(undefined, { timeZone: 'UTC', month: 'short', day: 'numeric', ...(year ? { year: 'numeric' } : {}) })
}

function label(b: ActivityBucket) {
  return b.start === b.end ? day(b.start) : `${day(b.start, false)} – ${day(b.end)}`
}

const ticks = computed(() => {
  const n = buckets.value.length
  if (n === 0) return []
  const idx = n <= 8 ? buckets.value.map((_, i) => i) : [0, Math.floor(n / 2), n - 1]
  // With three spread ticks the outer ones hug the plot edges, so they cannot overflow the viewBox.
  const edge = (i: number) => (n <= 8 ? 'middle' : i === 0 ? 'start' : i === n - 1 ? 'end' : 'middle')
  const offset = { start: 0, middle: slot.value / 2, end: slot.value }
  return idx.map(i => ({ i, x: PAD.left + i * slot.value + offset[edge(i)], text: day(buckets.value[i].start, false), anchor: edge(i) }))
})

const tip = computed(() => {
  if (hover.value === null) return null
  const b = buckets.value[hover.value]
  const left = ((PAD.left + (hover.value + 0.5) * slot.value) / W) * 100
  return { b, left: Math.min(82, Math.max(18, left)) }
})
</script>

<template>
  <div class="activity">
    <div class="activity-head">
      <div class="activity-legend">
        <span><i class="swatch swatch-install"></i> Installs <strong>{{ totals.installs.toLocaleString() }}</strong></span>
        <span><i class="swatch swatch-uninstall"></i> Uninstalls <strong>{{ totals.uninstalls.toLocaleString() }}</strong></span>
        <span v-if="weekly" class="text-muted">per week</span>
      </div>
      <button class="btn btn-ghost btn-sm" @click="showTable = !showTable">
        <span class="mdi" :class="showTable ? 'mdi-chart-bar' : 'mdi-table'"></span> {{ showTable ? 'Chart' : 'Table' }}
      </button>
    </div>

    <div v-if="showTable" class="table-wrapper activity-table">
      <table>
        <thead><tr><th>{{ weekly ? 'Week' : 'Day' }}</th><th class="text-right">Installs</th><th class="text-right">Uninstalls</th></tr></thead>
        <tbody>
          <tr v-for="b in [...buckets].reverse()" :key="b.start">
            <td>{{ label(b) }}</td>
            <td class="text-right">{{ b.installs }}</td>
            <td class="text-right">{{ b.uninstalls }}</td>
          </tr>
        </tbody>
      </table>
    </div>

    <div v-else class="activity-plot" @mouseleave="hover = null">
      <svg :viewBox="`0 0 ${W} ${H}`" role="img" :aria-label="`Installs and uninstalls, ${totals.installs} installs and ${totals.uninstalls} uninstalls`">
        <g class="grid">
          <line v-for="f in [0, 0.5, 1]" :key="f" :x1="PAD.left" :x2="W - PAD.right" :y1="y(top * f)" :y2="y(top * f)" />
          <text v-for="f in [0, 0.5, 1]" :key="`l${f}`" :x="PAD.left - 6" :y="y(top * f) + 3" text-anchor="end">{{ top * f }}</text>
        </g>
        <g v-for="(b, i) in buckets" :key="b.start">
          <rect
            class="hit" :class="{ on: hover === i }"
            :x="PAD.left + i * slot" :y="PAD.top" :width="slot" :height="plotH"
            @mouseenter="hover = i"
          />
          <path class="bar-install" :d="bar(x0(i), b.installs)" />
          <path class="bar-uninstall" :d="bar(x0(i) + barW + 2, b.uninstalls)" />
        </g>
        <g class="axis">
          <text v-for="t in ticks" :key="t.i" :x="t.x" :y="H - 6" :text-anchor="t.anchor">{{ t.text }}</text>
        </g>
      </svg>
      <div v-if="tip" class="activity-tip" :style="{ left: `${tip.left}%` }">
        <div class="tip-title">{{ label(tip.b) }}</div>
        <div><i class="swatch swatch-install"></i> Installs <strong>{{ tip.b.installs }}</strong></div>
        <div><i class="swatch swatch-uninstall"></i> Uninstalls <strong>{{ tip.b.uninstalls }}</strong></div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.activity {
  --series-install: #257de0;
  --series-uninstall: #f47230;
}
:global([data-theme="dark"]) .activity {
  --series-install: #338ced;
  --series-uninstall: #e76624;
}
.activity-head { display: flex; align-items: center; justify-content: space-between; gap: 12px; margin-bottom: 8px; }
.activity-legend { display: flex; flex-wrap: wrap; gap: 16px; font-size: 13px; color: var(--text-secondary); }
.activity-legend strong { color: var(--text-primary); margin-left: 2px; }
.swatch { display: inline-block; width: 10px; height: 10px; border-radius: 3px; margin-right: 4px; vertical-align: -1px; }
.swatch-install { background: var(--series-install); }
.swatch-uninstall { background: var(--series-uninstall); }
.activity-plot { position: relative; }
.activity-plot svg { width: 100%; height: auto; display: block; }
.grid line { stroke: var(--border-primary); stroke-width: 1; }
.grid text, .axis text { fill: var(--text-muted); font-size: 10px; }
.bar-install { fill: var(--series-install); pointer-events: none; }
.bar-uninstall { fill: var(--series-uninstall); pointer-events: none; }
.hit { fill: transparent; }
.hit.on { fill: var(--bg-hover); }
.activity-tip {
  position: absolute; top: 0; transform: translateX(-50%); pointer-events: none;
  background: var(--bg-primary); border: 1px solid var(--border-primary); border-radius: var(--radius-sm);
  box-shadow: var(--shadow); padding: 8px 10px; font-size: 12px; color: var(--text-secondary); white-space: nowrap;
}
.activity-tip strong { color: var(--text-primary); margin-left: 4px; }
.tip-title { font-weight: 600; color: var(--text-primary); margin-bottom: 4px; }
.activity-table { max-height: 220px; overflow-y: auto; }
</style>
