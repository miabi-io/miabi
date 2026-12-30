<script setup lang="ts">
import { useRouter } from 'vue-router'
import Sparkline from '@/components/Sparkline.vue'
import AnalyticsShell from './AnalyticsShell.vue'
import StatTile from './StatTile.vue'
import RequestsChart from './RequestsChart.vue'
import StatusPie from './StatusPie.vue'
import Breakdown from './Breakdown.vue'
import type { AnalyticsReport } from '@/api/analytics'
import { fmtNum, fmtBytes, fmtMs, fmtPct, delta } from './format'

const router = useRouter()

// Rate of n over the range's total requests (0..1).
function rate(n: number, total: number): number {
  return total > 0 ? n / total : 0
}
// Quiet buckets carry no latency, so they'd drag the sparkline to zero.
function latency(r: AnalyticsReport): number[] {
  return r.series.filter((p) => p.requests > 0).map((p) => p.p95_latency_ms)
}
</script>

<template>
  <AnalyticsShell v-slot="{ report }">
    <div class="a-grid">
      <StatTile :label="$t('dashboard.analytics.requests')" icon="mdi-swap-horizontal" :value="fmtNum(report.totals.requests)"
        :delta="delta(report.totals.requests, report.compare?.requests)" />
      <StatTile :label="$t('analytics.uniqueVisitors')" icon="mdi-account-multiple-outline" :value="fmtNum(report.totals.unique_visitors)"
        :delta="delta(report.totals.unique_visitors, report.compare?.unique_visitors)" />
      <StatTile :label="$t('analytics.dataServed')" icon="mdi-swap-vertical" :value="fmtBytes(report.totals.bytes_in + report.totals.bytes_out)"
        :delta="delta(report.totals.bytes_out, report.compare?.bytes_out)">
        <template #sub>
          <span class="mdi mdi-arrow-down-thin io-in" :title="$t('analytics.inboundRequestsReceived')"></span>{{ $t('analytics.bytesIn', { bytes: fmtBytes(report.totals.bytes_in) }) }}
          <span class="io-dot">·</span>
          <span class="mdi mdi-arrow-up-thin io-out" :title="$t('analytics.outboundResponsesSent')"></span>{{ $t('analytics.bytesOut', { bytes: fmtBytes(report.totals.bytes_out) }) }}
        </template>
      </StatTile>
      <StatTile :label="$t('analytics.serverErrors5xx')" icon="mdi-alert-octagon-outline"
        :value="fmtPct(rate(report.status.s5xx, report.totals.requests))"
        :danger="rate(report.status.s5xx, report.totals.requests) >= 0.01" invert
        :sub="$t('analytics.clientErrorsRate', { pct: fmtPct(rate(report.status.s4xx, report.totals.requests)) })" />
    </div>

    <div class="card">
      <div class="a-card-header">
        <h3>{{ $t('analytics.requestsOverTime') }}</h3>
        <span class="a-muted">{{ $t('analytics.requestsCount', { count: fmtNum(report.totals.requests) }) }} · {{ $t(`analytics.per.${report.granularity}`) }}</span>
      </div>
      <div class="card-body">
        <RequestsChart v-if="report.series.length" :series="report.series" :granularity="report.granularity" />
        <p v-else class="a-muted">{{ $t('analytics.notEnoughDataPointsTo') }}</p>
      </div>
    </div>

    <div class="two-col">
      <div class="card">
        <div class="a-card-header"><h3>{{ $t('analytics.statusCodes') }}</h3></div>
        <div class="card-body">
          <StatusPie :status="report.status" />
          <div class="perf-inline">
            <span>{{ $t('analytics.avgValue', { value: fmtMs(report.totals.avg_latency_ms) }) }}</span>
            <span>p95 {{ fmtMs(report.totals.p95_latency_ms) }}</span>
            <Sparkline v-if="latency(report).length > 1" :values="latency(report)" :width="180" :height="34" stroke="var(--warning-600)" />
          </div>
        </div>
      </div>

      <Breakdown
        :title="$t('dashboard.analytics.topCountries')"
        :items="report.web.top_countries"
        kind="country"
        :limit="8"
        :empty-hint="$t('analytics.countryNeedsGeoip')"
        :credit="report.geoip"
      >
        <template #action>
          <a class="a-muted" href="#" @click.prevent="router.push('/analytics/http')">{{ $t('analytics.viewMap') }}</a>
        </template>
      </Breakdown>
    </div>
  </AnalyticsShell>
</template>

<style scoped>
.two-col { display: grid; grid-template-columns: repeat(auto-fit, minmax(340px, 1fr)); gap: 14px; margin-top: 16px; }
.perf-inline { display: flex; align-items: center; gap: 16px; margin-top: 14px; font-size: 13px; color: var(--text-secondary); }
.io-in { color: var(--success-600); font-size: 15px; vertical-align: -2px; }
.io-out { color: #2563eb; font-size: 15px; vertical-align: -2px; }
.io-dot { margin: 0 3px; color: var(--text-muted); }
</style>
