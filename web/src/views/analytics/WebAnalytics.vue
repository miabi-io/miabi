<script setup lang="ts">
import { storeToRefs } from 'pinia'
import { useWorkspaceStore } from '@/stores/workspace'
import AnalyticsShell from './AnalyticsShell.vue'
import StatTile from './StatTile.vue'
import Breakdown from './Breakdown.vue'
import type { AnalyticsReport } from '@/api/analytics'
import { fmtNum, delta } from './format'

const ws = useWorkspaceStore()
const { contextLabel } = storeToRefs(ws)

function perVisitor(r: AnalyticsReport): string {
  return r.web.unique_visitors ? (r.totals.requests / r.web.unique_visitors).toFixed(1) : '—'
}
function botPct(r: AnalyticsReport): number {
  const t = r.web.bot_requests + r.web.human_requests
  return t ? (r.web.bot_requests / t) * 100 : 0
}
</script>

<template>
  <AnalyticsShell v-slot="{ report }">
    <h2 class="web-title">{{ $t('analytics.webAnalyticsFor', { name: contextLabel }) }}</h2>

    <div class="a-grid">
      <StatTile :label="$t('analytics.uniqueVisitors')" icon="mdi-account-multiple-outline" :value="fmtNum(report.web.unique_visitors)"
        :sub="$t('analytics.visitorsMethod')"
        :delta="delta(report.web.unique_visitors, report.compare?.unique_visitors)" />
      <StatTile :label="$t('analytics.pageViews')" icon="mdi-eye-outline" :value="fmtNum(report.totals.requests)"
        :delta="delta(report.totals.requests, report.compare?.requests)" />
      <StatTile :label="$t('analytics.viewsPerVisitor')" icon="mdi-account-eye-outline" :value="perVisitor(report)" />
      <StatTile :label="$t('analytics.humanTraffic')" icon="mdi-account-check-outline" :value="fmtNum(report.web.human_requests)"
        :sub="$t('analytics.botRequests', { count: fmtNum(report.web.bot_requests) })" />
    </div>

    <div class="card">
      <div class="a-card-header"><h3>{{ $t('analytics.humanVsBot') }}</h3><span class="a-muted">{{ $t('analytics.automatedPct', { pct: botPct(report).toFixed(1) }) }}</span></div>
      <div class="card-body">
        <div class="status-bar">
          <div class="seg seg-2xx" :style="{ width: (100 - botPct(report)) + '%' }"></div>
          <div class="seg seg-4xx" :style="{ width: botPct(report) + '%' }"></div>
        </div>
        <div class="status-legend">
          <span><i class="dot dot-2xx"></i> {{ $t('analytics.human') }} <b>{{ fmtNum(report.web.human_requests) }}</b></span>
          <span><i class="dot dot-4xx"></i> {{ $t('analytics.bot') }} <b>{{ fmtNum(report.web.bot_requests) }}</b></span>
        </div>
      </div>
    </div>

    <div class="break-grid">
      <Breakdown :title="$t('analytics.topPages')" :items="report.web.top_paths" :limit="15" other-key="analytics.otherPaths" />
      <Breakdown :title="$t('analytics.referrers')" :items="report.web.top_referrers" />
      <Breakdown :title="$t('analytics.countries')" :items="report.web.top_countries" kind="country" :limit="15" other-key="analytics.otherCountries"
        :empty-hint="$t('analytics.countryNeedsGeoip')" :credit="report.geoip" />
      <Breakdown :title="$t('analytics.browsers')" :items="report.web.top_browsers" />
      <Breakdown :title="$t('analytics.operatingSystems')" :items="report.web.top_os" />
      <Breakdown :title="$t('analytics.devices')" :items="report.web.top_devices" />
    </div>

    <div class="ua-grid">
      <Breakdown :title="$t('analytics.topUserAgents')" :items="report.web.top_user_agents" scroll share searchable
        :empty-hint="$t('analytics.noUserAgents')" />
    </div>
  </AnalyticsShell>
</template>

<style scoped>
.web-title { margin: 0 0 14px; font-size: 18px; color: var(--text-primary); }
.break-grid { margin-top: 16px; }
.ua-grid { margin-top: 14px; }
.ua-grid :deep(.brow-label) { font-family: 'JetBrains Mono', monospace; font-size: 11px; }
</style>
