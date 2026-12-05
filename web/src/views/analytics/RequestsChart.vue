<script setup lang="ts">
// The series arrives gap-filled, so column N is always one bucket after N-1.
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import type { AnalyticsSeriesPoint } from '@/api/analytics'
import { fmtBytes, fmtNum, fmtMs, niceAxisMax } from './format'
import { buildTicks, bucketLabel, type Granularity } from './timeaxis'

const props = withDefaults(
  defineProps<{
    series: AnalyticsSeriesPoint[]
    granularity: Granularity
    height?: number
    metric?: 'requests' | 'bytes'
  }>(),
  { height: 200, metric: 'requests' },
)
const isBytes = computed(() => props.metric === 'bytes')
const fmtValue = (n: number) => (isBytes.value ? fmtBytes(n) : fmtNum(n))
const valueOf = (p: AnalyticsSeriesPoint) => (isBytes.value ? p.bytes_in + p.bytes_out : p.requests)

const plot = ref<HTMLElement | null>(null)
const width = ref(720)
const hover = ref<number | null>(null)
let ro: ResizeObserver | null = null

onMounted(() => {
  if (!plot.value) return
  width.value = plot.value.clientWidth
  ro = new ResizeObserver((entries) => {
    width.value = entries[0].contentRect.width
  })
  ro.observe(plot.value)
})
onBeforeUnmount(() => ro?.disconnect())

const peak = computed(() => Math.max(0, ...props.series.map(valueOf)))
const axisMax = computed(() => niceAxisMax(peak.value))
const times = computed(() => props.series.map((p) => new Date(p.t)))
const ticks = computed(() => buildTicks(times.value, props.granularity, width.value))

// Three gridlines is enough on a 200px plot; more is chart junk.
const yTicks = computed(() =>
  [1, 0.5, 0].map((f) => ({ f, pct: f * 100, label: fmtValue(axisMax.value * f) })),
)

interface Segment {
  cls: string
  h: number
}

// Built top-down so the topmost non-empty segment can carry the rounded cap.
const columns = computed(() =>
  props.series.map((p) => {
    const e5 = Math.max(0, p.errors_5xx)
    const e4 = Math.max(0, p.errors_4xx)
    const ok = Math.max(0, p.requests - e4 - e5)
    const bin = Math.max(0, p.bytes_in)
    const bout = Math.max(0, p.bytes_out)
    const raw = isBytes.value
      ? [{ cls: 'b-out', h: bout }, { cls: 'b-in', h: bin }]
      : [{ cls: 'b-5xx', h: e5 }, { cls: 'b-4xx', h: e4 }, { cls: 'b-ok', h: ok }]
    const segs: Segment[] = raw.filter((s) => s.h > 0).map((s) => ({ cls: s.cls, h: (s.h / axisMax.value) * 100 }))
    return { empty: valueOf(p) === 0, segs, ok, e4, e5, bin, bout }
  }),
)

function centerPct(i: number): number {
  return ((i + 0.5) / Math.max(1, props.series.length)) * 100
}

function onMove(e: PointerEvent) {
  const el = plot.value
  if (!el || !props.series.length) return
  const r = el.getBoundingClientRect()
  const i = Math.floor(((e.clientX - r.left) / r.width) * props.series.length)
  hover.value = Math.min(props.series.length - 1, Math.max(0, i))
}

function onKey(e: KeyboardEvent) {
  const n = props.series.length
  if (!n) return
  if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') {
    const cur = hover.value ?? (e.key === 'ArrowLeft' ? n : -1)
    hover.value = Math.min(n - 1, Math.max(0, cur + (e.key === 'ArrowLeft' ? -1 : 1)))
    e.preventDefault()
  } else if (e.key === 'Escape') {
    hover.value = null
  }
}

const active = computed(() => {
  const i = hover.value
  if (i === null || !props.series[i]) return null
  return { i, point: props.series[i], col: columns.value[i], at: times.value[i] }
})

const tipStyle = computed(() => {
  const i = hover.value
  if (i === null) return {}
  const pct = centerPct(i)
  const shift = pct < 25 ? '0%' : pct > 75 ? '-100%' : '-50%'
  return { left: `${pct}%`, transform: `translateX(${shift})` }
})

const { t } = useI18n()
const summary = computed(() =>
  t(isBytes.value ? 'analytics.dataSummary' : 'analytics.requestsSummary', {
    per: t(`analytics.per.${props.granularity}`), n: props.series.length, peak: fmtValue(peak.value),
  }),
)
</script>

<template>
  <div class="rc">
    <!-- A custom property so the narrow-screen clamp still wins over the prop. -->
    <div class="rc-frame" :style="{ '--rc-height': height + 'px' }">
      <div class="rc-yaxis">
        <span v-for="t in yTicks" :key="t.f" class="rc-ylabel" :style="{ bottom: t.pct + '%' }">{{ t.label }}</span>
      </div>

      <div
        ref="plot"
        class="rc-plot"
        tabindex="0"
        role="img"
        :aria-label="summary"
        @pointermove="onMove"
        @pointerleave="hover = null"
        @blur="hover = null"
        @keydown="onKey"
      >
        <div class="rc-grid" aria-hidden="true">
          <i v-for="t in yTicks" :key="t.f" :style="{ bottom: t.pct + '%' }"></i>
        </div>

        <div class="rc-cols">
          <div
            v-for="(c, i) in columns"
            :key="i"
            class="rc-col"
            :class="{ on: hover === i }"
          >
            <div class="rc-stack">
              <div
                v-for="(s, si) in c.segs"
                :key="si"
                class="rc-bar"
                :class="[s.cls, { cap: si === 0, gap: si < c.segs.length - 1 }]"
                :style="{ height: s.h + '%' }"
              ></div>
              <div v-if="c.empty" class="rc-zero"></div>
            </div>
          </div>
        </div>

        <div v-if="active" class="rc-tip" :style="tipStyle">
          <div class="rc-tip-time">{{ bucketLabel(active.at, granularity) }}</div>
          <template v-if="!active.col.empty && isBytes">
            <div class="rc-tip-row">
              <i class="k k-in"></i><span>{{ $t('analytics.inboundRequestsReceived') }}</span><b>{{ fmtBytes(active.col.bin) }}</b>
            </div>
            <div class="rc-tip-row">
              <i class="k k-out"></i><span>{{ $t('analytics.outboundResponsesSent') }}</span><b>{{ fmtBytes(active.col.bout) }}</b>
            </div>
            <div class="rc-tip-foot">
              {{ $t('analytics.requestsCount', { count: fmtNum(active.point.requests) }) }}
            </div>
          </template>
          <template v-else-if="!active.col.empty">
            <div class="rc-tip-row">
              <i class="k k-ok"></i><span>{{ $t('analytics.success') }}</span><b>{{ fmtNum(active.col.ok) }}</b>
            </div>
            <div class="rc-tip-row">
              <i class="k k-4xx"></i><span>{{ $t('analytics.clientErrors') }}</span><b>{{ fmtNum(active.col.e4) }}</b>
            </div>
            <div class="rc-tip-row">
              <i class="k k-5xx"></i><span>{{ $t('dashboard.analytics.serverErrors') }}</span><b>{{ fmtNum(active.col.e5) }}</b>
            </div>
            <div class="rc-tip-foot">
              {{ $t('analytics.requestsCount', { count: fmtNum(active.point.requests) }) }} · p95 {{ fmtMs(active.point.p95_latency_ms) }}
            </div>
          </template>
          <!-- A quiet bucket has no percentiles to report — zeroes would read as data. -->
          <div v-else class="rc-tip-foot no-top">{{ $t('analytics.noTraffic') }}</div>
        </div>
      </div>

      <div class="rc-xaxis" aria-hidden="true">
        <span
          v-for="t in ticks"
          :key="t.i"
          class="rc-xlabel"
          :class="{ major: t.major, 'pin-l': centerPct(t.i) < 6, 'pin-r': centerPct(t.i) > 94 }"
          :style="{ left: centerPct(t.i) + '%' }"
        >{{ t.text }}</span>
      </div>
    </div>

    <div v-if="isBytes" class="a-legend">
      <span><i class="dot dot-in"></i>{{ $t('analytics.inboundRequestsReceived') }}</span>
      <span><i class="dot dot-out"></i>{{ $t('analytics.outboundResponsesSent') }}</span>
    </div>
    <div v-else class="a-legend">
      <span><i class="dot dot-ok"></i>{{ $t('analytics.success') }}</span>
      <span><i class="dot dot-4xx"></i>{{ $t('analytics.clientErrors4xx') }}</span>
      <span><i class="dot dot-5xx"></i>{{ $t('analytics.serverErrors5xx') }}</span>
    </div>
  </div>
</template>

<style scoped>
/* y labels | plot, with the x axis under the plot only. */
.rc-frame { display: grid; grid-template-columns: auto 1fr; grid-template-rows: var(--rc-height, 200px) auto; column-gap: 8px; }

.rc-yaxis { position: relative; width: 38px; }
.rc-ylabel {
  position: absolute; right: 0; transform: translateY(50%);
  font-size: 11px; color: var(--text-muted); font-variant-numeric: tabular-nums; white-space: nowrap;
}

.rc-plot { position: relative; outline: none; }
.rc-plot:focus-visible { box-shadow: var(--shadow-focus); border-radius: 6px; }

.rc-grid { position: absolute; inset: 0; }
.rc-grid i { position: absolute; left: 0; right: 0; height: 1px; background: var(--border-primary); }

.rc-cols { position: absolute; inset: 0; display: flex; align-items: flex-end; gap: 2px; }
.rc-col { flex: 1 1 0; min-width: 2px; height: 100%; display: flex; align-items: flex-end; justify-content: center; border-radius: 3px; }
.rc-col.on { background: var(--bg-tertiary); }

/* Bars are capped so a 7-day range doesn't draw 70px slabs; overflow absorbs segment-gap pixels. */
.rc-stack { width: 100%; max-width: 26px; height: 100%; display: flex; flex-direction: column; justify-content: flex-end; overflow: hidden; }
.rc-bar { width: 100%; min-height: 2px; }
.rc-bar.cap { border-radius: 3px 3px 0 0; }
/* 2px of card surface separates touching segments — no strokes. */
.rc-bar.gap { margin-bottom: 2px; }
.b-ok { background: var(--chart-2xx); }
.b-4xx { background: var(--chart-4xx); }
.b-5xx { background: var(--chart-5xx); }
.b-in, .k-in, .dot-in { background: var(--success-600); }
.b-out, .k-out, .dot-out { background: #2563eb; }
/* A bucket with no traffic keeps a baseline mark, so "zero" never reads as "missing". */
.rc-zero { height: 2px; background: var(--border-primary); border-radius: 1px; }

.rc-xaxis { position: relative; grid-column: 2; height: 20px; margin-top: 8px; }
.rc-xlabel {
  position: absolute; top: 0; transform: translateX(-50%);
  font-size: 11px; color: var(--text-muted); white-space: nowrap; font-variant-numeric: tabular-nums;
}
.rc-xlabel.major { color: var(--text-secondary); font-weight: 600; }
.rc-xlabel.pin-l { transform: none; }
.rc-xlabel.pin-r { transform: translateX(-100%); }

.rc-tip {
  position: absolute; top: 6px; z-index: 2; pointer-events: none;
  min-width: 168px; padding: 8px 10px;
  background: var(--bg-sidebar); color: #fff;
  border-radius: 8px; box-shadow: var(--shadow-md); font-size: 12px;
}
.rc-tip-time { font-size: 11px; opacity: 0.72; margin-bottom: 6px; white-space: nowrap; }
.rc-tip-row { display: flex; align-items: center; gap: 7px; line-height: 1.7; }
.rc-tip-row span { flex: 1; opacity: 0.72; }
.rc-tip-row b { font-variant-numeric: tabular-nums; }
.rc-tip-foot { margin-top: 6px; padding-top: 6px; border-top: 1px solid rgba(255, 255, 255, 0.14); font-size: 11px; opacity: 0.72; white-space: nowrap; }
.rc-tip-foot.no-top { margin-top: 0; padding-top: 0; border-top: none; }
.k { width: 10px; height: 2px; border-radius: 1px; flex: 0 0 auto; }
.k-ok { background: var(--chart-2xx); }
.k-4xx { background: var(--chart-4xx); }
.k-5xx { background: var(--chart-5xx); }

@media (max-width: 639px) {
  .rc-frame { grid-template-rows: min(var(--rc-height, 200px), 160px) auto; }
}
</style>
