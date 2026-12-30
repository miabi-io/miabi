<script setup lang="ts">
import AnalyticsShell from './AnalyticsShell.vue'
import Breakdown from './Breakdown.vue'
import GeoCredit from './GeoCredit.vue'
import StatusPie from './StatusPie.vue'
import StatTile from './StatTile.vue'
import RequestsChart from './RequestsChart.vue'
import WorldMap from '@/components/WorldMap.vue'
import { ref } from 'vue'
import type { AnalyticsReport, Category } from '@/api/analytics'
import { fmtNum, fmtBytes, fmtPct, delta } from './format'
import { useAuthStore } from '@/stores/auth'

const auth = useAuthStore()

const GEOIP_DOCS = 'https://docs.miabi.io/docs/operations/analytics#geoip-database'

// Hovering a list row lights up its country; a click (map or row) pins one.
const hovered = ref<string | null>(null)
const selected = ref<string | null>(null)
function toggle(alpha2: string) {
  selected.value = selected.value === alpha2 ? null : alpha2
}

const metric = ref<'requests' | 'bytes'>('requests')

// Every request carries a path, so the remainder is the long tail the server's top-K dropped.
function untracked(total: number, items: Category[]): number {
  return total - items.reduce((n, i) => n + i.count, 0)
}
function rate(n: number, total: number): number {
  return total > 0 ? n / total : 0
}
function perRequest(bytes: number, r: AnalyticsReport): string {
  return fmtBytes(r.totals.requests > 0 ? bytes / r.totals.requests : 0)
}
function share(n: number, r: AnalyticsReport): string {
  return fmtPct(rate(n, r.totals.requests))
}
</script>

<template>
  <AnalyticsShell v-slot="{ report }">
    <div class="http-page">
      <div v-if="report.web.top_countries.length" class="card">
        <div class="a-card-header">
          <h3>{{ $t('analytics.requestsByCountry') }}</h3>
          <span class="a-muted">{{ $t('analytics.requestsCount', { count: fmtNum(report.totals.requests) }) }} · {{ $t('analytics.countryCount', report.web.top_countries.length) }}</span>
        </div>
        <div class="card-body">
          <WorldMap :countries="report.web.top_countries" :highlight="hovered ?? selected" @select="toggle" />
          <GeoCredit :credit="report.geoip" />
          <p v-if="report.geoip_credit_missing && auth.isAdmin" class="geo-missing">
            <span class="mdi mdi-alert-outline"></span>
            {{ $t('analytics.geoipCreditMissing') }}
            <router-link to="/admin/settings">{{ $t('analytics.geoipCreditSet') }}</router-link>
          </p>
        </div>
      </div>
      <!-- Miabi ships no GeoIP database (licensing), so the missing map is a setup hint, not a page-sized gap. -->
      <div v-else class="geo-notice">
        <span class="mdi mdi-earth-off"></span>
        <span>
          <i18n-t keypath="analytics.geoipHint" tag="span">
            <template #path><code>/etc/miabi/geoip/country.mmdb</code></template>
          </i18n-t>
          <a :href="GEOIP_DOCS" target="_blank" rel="noopener">{{ $t('analytics.whereToGetOne') }}</a>
        </span>
      </div>

      <div class="a-grid">
        <StatTile :label="$t('dashboard.analytics.requests')" icon="mdi-swap-horizontal" :value="fmtNum(report.totals.requests)"
          :delta="delta(report.totals.requests, report.compare?.requests)" />
        <StatTile :label="$t('analytics.dataTransferred')" icon="mdi-swap-vertical" :value="fmtBytes(report.totals.bytes_in + report.totals.bytes_out)"
          :delta="delta(report.totals.bytes_in + report.totals.bytes_out, report.compare && report.compare.bytes_in + report.compare.bytes_out)">
          <template #sub>
            <span class="mdi mdi-arrow-down-thin io-in" :title="$t('analytics.inboundRequestsReceived')"></span>{{ $t('analytics.bytesIn', { bytes: fmtBytes(report.totals.bytes_in) }) }}
            <span class="io-dot">·</span>
            <span class="mdi mdi-arrow-up-thin io-out" :title="$t('analytics.outboundResponsesSent')"></span>{{ $t('analytics.bytesOut', { bytes: fmtBytes(report.totals.bytes_out) }) }}
          </template>
        </StatTile>
        <StatTile :label="$t('analytics.avgResponseSize')" icon="mdi-file-download-outline" :value="perRequest(report.totals.bytes_out, report)"
          :sub="report.totals.bytes_in >= report.totals.requests ? $t('analytics.avgRequestSize', { bytes: perRequest(report.totals.bytes_in, report) }) : undefined" />
        <StatTile :label="$t('analytics.errorRate')" icon="mdi-alert-circle-outline" :value="fmtPct(report.totals.error_rate)"
          :delta="delta(report.totals.error_rate, report.compare?.error_rate)" invert
          :danger="rate(report.status.s5xx, report.totals.requests) >= 0.01"
          :sub="$t('analytics.errorSplit', { c4: share(report.status.s4xx, report), c5: share(report.status.s5xx, report) })" />
      </div>

      <div class="card">
        <div class="a-card-header">
          <h3>{{ $t('analytics.trafficOverTime') }}</h3>
          <div class="metric-switch" role="tablist" :aria-label="$t('analytics.trafficOverTime')">
            <button type="button" role="tab" :aria-selected="metric === 'requests'" :class="{ on: metric === 'requests' }" @click="metric = 'requests'">
              {{ $t('dashboard.analytics.requests') }}
            </button>
            <button type="button" role="tab" :aria-selected="metric === 'bytes'" :class="{ on: metric === 'bytes' }" @click="metric = 'bytes'">
              {{ $t('analytics.dataTransferred') }}
            </button>
          </div>
        </div>
        <div class="card-body">
          <RequestsChart v-if="report.series.length" :series="report.series" :granularity="report.granularity" :metric="metric" />
          <p v-else class="a-muted">{{ $t('analytics.notEnoughDataPointsTo') }}</p>
        </div>
      </div>

      <div class="break-grid">
        <Breakdown v-if="report.web.top_countries.length" :title="$t('analytics.countries')" :items="report.web.top_countries" kind="country" scroll share searchable linked
          :total="report.totals.requests" :active="selected"
          @hover="hovered = $event" @select="toggle" />

        <div class="card">
          <div class="a-card-header"><h3>{{ $t('analytics.statusCodes') }}</h3></div>
          <div class="card-body">
            <StatusPie :status="report.status" />
            <div v-if="report.web.top_methods.length" class="methods">
              <div class="methods-title">{{ $t('analytics.httpMethods') }}</div>
              <div class="method-chips">
                <span v-for="m in report.web.top_methods" :key="m.label" class="method-chip">
                  <b>{{ m.label }}</b> {{ fmtNum(m.count) }} <span class="a-muted">{{ share(m.count, report) }}</span>
                </span>
              </div>
            </div>
          </div>
        </div>

        <Breakdown :title="$t('analytics.referrers')" :items="report.web.top_referrers" scroll />

        <Breakdown :class="{ wide: !report.web.top_countries.length }" :title="$t('analytics.topPaths')" :items="report.web.top_paths" scroll share searchable
          :total="report.totals.requests" other-key="analytics.otherPaths"
          :untracked="untracked(report.totals.requests, report.web.top_paths)" />
      </div>
    </div>
  </AnalyticsShell>
</template>

<style scoped>
.geo-missing { margin: 10px 0 0; font-size: 12px; color: var(--warning-600); }
.http-page { display: flex; flex-direction: column; gap: 16px; }
.http-page > .a-grid { margin-bottom: 0; }
.break-grid { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 14px; }
.break-grid > .wide { grid-column: 1 / -1; }
@media (max-width: 899px) {
  .break-grid { grid-template-columns: minmax(0, 1fr); }
}

.metric-switch { display: inline-flex; border: 1px solid var(--border-primary); border-radius: 8px; overflow: hidden; }
.metric-switch button { border: 0; background: transparent; padding: 5px 12px; font-size: 12.5px; color: var(--text-secondary); cursor: pointer; }
.metric-switch button + button { border-left: 1px solid var(--border-primary); }
.metric-switch button.on { background: var(--primary-500); color: #fff; }

.geo-notice {
  display: flex; align-items: center; gap: 10px;
  padding: 10px 14px; border: 1px dashed var(--border-primary); border-radius: 10px;
  font-size: 13px; color: var(--text-secondary);
}
.geo-notice > .mdi { font-size: 18px; color: var(--text-muted); flex-shrink: 0; }
.geo-notice a { margin-left: 6px; white-space: nowrap; }

.methods { margin-top: 16px; padding-top: 14px; border-top: 1px solid var(--border-primary); }
.methods-title { font-size: 12px; font-weight: 600; color: var(--text-secondary); margin-bottom: 8px; }
.method-chips { display: flex; flex-wrap: wrap; gap: 6px; }
.method-chip { font-size: 12.5px; padding: 3px 10px; border-radius: 999px; background: var(--bg-tertiary); font-variant-numeric: tabular-nums; }
.method-chip b { font-weight: 600; margin-right: 2px; }

.io-in { color: var(--success-600); font-size: 15px; vertical-align: -2px; }
.io-out { color: #2563eb; font-size: 15px; vertical-align: -2px; }
.io-dot { margin: 0 3px; color: var(--text-muted); }
</style>
