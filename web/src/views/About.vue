<script setup lang="ts">
import { ref, computed, onMounted } from 'vue'
import { infoApi } from '@/api/info'
import { copyText } from '@/utils/clipboard'
import type { AppInfo } from '@/api/types'
import { useComponents } from '@/composables/useComponents'
import { relativeTime } from '@/utils/time'
import { useAuthStore } from '@/stores/auth'
import { useLicenseStore } from '@/stores/license'
import { useThemeStore } from '@/stores/theme'
import { themedLogo } from '@/stores/brand'
import MiabiWordmark from '@/components/MiabiWordmark.vue'

const auth = useAuthStore()
const license = useLicenseStore()
const theme = useThemeStore()

const info = ref<AppInfo | null>(null)
const { components } = useComponents()
const copied = ref(false)

const docsUrl = ((import.meta.env.VITE_API_URL as string) || '/api/v1').replace(/\/api\/v1\/?$/, '') + '/docs'
const currentYear = new Date().getFullYear()

// Edition badge: only meaningful once the license store has loaded.
const edition = computed(() => (license.loaded ? license.edition : null))
const editionLabel = computed(() => {
  switch (edition.value) {
    case 'enterprise':
      return 'Enterprise'
    case 'community':
      return 'Community'
    default:
      return null
  }
})

const resources = [
  { label: 'about.link.website', icon: 'mdi-web', href: 'https://miabi.io' },
  { label: 'about.link.documentation', icon: 'mdi-book-open-page-variant-outline', href: 'https://docs.miabi.io' },
  { label: 'about.link.sourceCode', icon: 'mdi-github', href: 'https://github.com/miabi-io/miabi' },
  { label: 'about.link.reportIssue', icon: 'mdi-bug-outline', href: 'https://github.com/miabi-io/miabi/issues' },
]

const ecosystem = [
  { name: 'Goma Gateway', desc: 'about.eco.goma', href: 'https://github.com/jkaninda/goma-gateway', icon: 'mdi-transit-connection-variant' },
  { name: 'Posta', desc: 'about.eco.posta', href: 'https://github.com/goposta/posta', icon: 'mdi-email-outline' },
  { name: 'pg-bkup', desc: 'about.eco.pgBkup', href: 'https://github.com/jkaninda/pg-bkup', icon: 'mdi-database-outline' },
  { name: 'mysql-bkup', desc: 'about.eco.mysqlBkup', href: 'https://github.com/jkaninda/mysql-bkup', icon: 'mdi-database-outline' },
  { name: 'mongodb-bkup', desc: 'about.eco.mongoBkup', href: 'https://github.com/jkaninda/mongodb-bkup', icon: 'mdi-leaf' },
  { name: 'volume-bkup', desc: 'about.eco.volumeBkup', href: 'https://github.com/jkaninda/volume-bkup', icon: 'mdi-harddisk' },
]

async function load() {
  try {
    info.value = (await infoApi.get()).data.data
  } catch {
    info.value = null
  }
  license.load().catch(() => {})
}
onMounted(load)

// The exact timestamp goes in the title; the date is what someone is checking.
const buildDate = computed(() => {
  const raw = info.value?.build_date
  if (!raw) return null
  const d = new Date(raw)
  if (Number.isNaN(d.getTime())) return null
  return { label: d.toLocaleDateString(undefined, { year: 'numeric', month: 'long', day: 'numeric' }), exact: d.toLocaleString() }
})

function copyVersion() {
  // Version and commit alone don't distinguish two builds of the same commit, so the date goes in the bug report.
  const parts = [
    `${info.value?.name ?? 'Miabi'} ${info.value?.version ?? ''}`.trim(),
    info.value?.commit_id ? `(${info.value.commit_id})` : '',
    buildDate.value ? `built ${buildDate.value.exact}` : '',
  ].filter(Boolean)
  const v = parts.join(' ')
  void copyText(v).then((ok) => {
    if (!ok) return
    copied.value = true
    setTimeout(() => (copied.value = false), 1500)
  })
}
</script>

<template>
  <div class="about">
    <!-- Hero -->
    <section class="hero">
      <img :src="themedLogo({}, theme.isDark)" :alt="$t('about.miabi')" class="hero-mark" />
      <h1 class="hero-title"><MiabiWordmark :height="32" /></h1>
      <p class="hero-tagline">{{ $t('about.tagline') }}</p>
      <div class="hero-badges">
        <span v-if="info" class="badge badge-neutral">v{{ info.version }}</span>
        <span v-if="editionLabel" class="badge edition" :class="`edition-${edition}`">{{ $t(`about.editionBadge.${edition}`) }}</span>
      </div>
    </section>

    <div class="grid">
      <!-- Build info -->
      <div class="card">
        <div class="card-header"><h2>{{ $t('about.build') }}</h2></div>
        <div class="card-body">
          <div class="kv"><span class="k">{{ $t('about.version') }}</span><span class="v">{{ info?.version ?? '—' }}</span></div>
          <div class="kv"><span class="k">{{ $t('about.commit') }}</span><span class="v mono">{{ info?.commit_id ?? '—' }}</span></div>
          <!-- Absent on a build with no ldflags; "unknown" in a date field would read as broken. -->
          <div class="kv">
            <span class="k">{{ $t('about.buildDate') }}</span>
            <span class="v" :title="buildDate?.exact">{{ buildDate?.label ?? '—' }}</span>
          </div>
          <div class="kv">
            <span class="k">{{ $t('about.edition') }}</span>
            <span class="v">{{ editionLabel ?? (auth.isAdmin ? '—' : $t('about.restricted')) }}</span>
          </div>
          <button class="btn btn-secondary btn-sm copy-btn" @click="copyVersion">
            <span class="mdi" :class="copied ? 'mdi-check' : 'mdi-content-copy'"></span>
            {{ copied ? $t('notify.common.copied') : $t('about.copyVersion') }}
          </button>
        </div>
      </div>

      <!-- About -->
      <div class="card">
        <div class="card-header"><h2>{{ $t('about.about') }}</h2></div>
        <div class="card-body">
          <p class="prose">{{ $t('about.intro') }}</p>
          <p class="prose">{{ $t('about.capabilities') }}</p>
        </div>
      </div>

      <!-- Components -->
      <div v-if="components.length" class="card components-card">
        <div class="card-header">
          <h2>{{ $t('about.components') }}</h2>
          <span class="text-muted text-sm">{{ $t('about.componentsHint') }}</span>
        </div>
        <div class="card-body table-wrap">
          <table class="components">
            <thead>
              <tr>
                <th>{{ $t('about.col.component') }}</th>
                <th>{{ $t('about.col.version') }}</th>
                <th>{{ $t('about.col.stability') }}</th>
                <th>{{ $t('about.col.format') }}</th>
                <th>{{ $t('about.col.status') }}</th>
                <th></th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="c in components" :key="c.id">
                <td>
                  <div class="comp-name">{{ c.name }}</div>
                  <div v-if="c.catalog" class="text-muted text-xs">
                    {{ c.catalog.synced_at
                      ? $t('about.catalog', { n: c.catalog.templates, when: relativeTime(c.catalog.synced_at) })
                      : $t('about.catalogNotSynced') }}
                  </div>
                </td>
                <td class="mono">{{ c.version }}</td>
                <td><span class="badge" :class="`stab-${c.stability}`">{{ $t(`about.stability.${c.stability}`) }}</span></td>
                <td class="mono text-muted">{{ c.format_version || '—' }}</td>
                <td><span class="status" :class="`st-${c.status}`">{{ $t(`about.status.${c.status}`) }}</span></td>
                <td class="right">
                  <a :href="c.changelog_url" target="_blank" rel="noopener noreferrer" class="changes-link">
                    {{ $t('about.changes') }} <span class="mdi mdi-open-in-new"></span>
                  </a>
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>

      <!-- Resources -->
      <div class="card">
        <div class="card-header"><h2>{{ $t('about.resources') }}</h2></div>
        <div class="card-body link-list">
          <a v-if="info?.openapi_docs" :href="docsUrl" target="_blank" rel="noopener noreferrer" class="link-row">
            <span class="mdi mdi-api"></span> {{ $t('about.apiReference') }} <span class="mdi mdi-open-in-new ext"></span>
          </a>
          <a v-for="r in resources" :key="r.label" :href="r.href" target="_blank" rel="noopener noreferrer" class="link-row">
            <span class="mdi" :class="r.icon"></span> {{ $t(r.label) }} <span class="mdi mdi-open-in-new ext"></span>
          </a>
          <router-link v-if="auth.isAdmin" to="/admin/license" class="link-row">
            <span class="mdi mdi-license"></span>{{ $t('about.licenseTitle') }}</router-link>
        </div>
      </div>

      <!-- Ecosystem -->
      <div class="card ecosystem-card">
        <div class="card-header"><h2>{{ $t('about.ecosystem') }}</h2></div>
        <div class="card-body ecosystem">
          <a v-for="e in ecosystem" :key="e.name" :href="e.href" target="_blank" rel="noopener noreferrer" class="eco-item">
            <span class="mdi eco-icon" :class="e.icon"></span>
            <span class="eco-text">
              <span class="eco-name">{{ e.name }} <span class="mdi mdi-open-in-new ext"></span></span>
              <span class="eco-desc">{{ $t(e.desc) }}</span>
            </span>
          </a>
        </div>
      </div>
    </div>

    <p class="legal">&copy; {{ currentYear }} Jonas Kaninda · AGPL-3.0 licensed</p>
  </div>
</template>

<style scoped>
.about {
  max-width: 920px;
  margin: 0 auto;
}
.hero {
  text-align: center;
  padding: 28px 0 24px;
}
.hero-mark {
  width: 64px;
  height: 64px;
  margin-bottom: 14px;
}
.hero-title {
  display: flex;
  justify-content: center;
  margin: 0;
  color: var(--text-primary);
  --wm-accent: var(--primary-500);
}
.hero-tagline {
  margin: 8px 0 16px;
  color: var(--text-secondary, var(--text-muted));
  font-size: 15px;
}
.hero-badges {
  display: flex;
  gap: 8px;
  justify-content: center;
}
.badge.edition {
  font-weight: 600;
}
.edition-enterprise {
  background: var(--accent-bg, rgba(99, 102, 241, 0.12));
  color: var(--accent, #6366f1);
}
.edition-community {
  background: var(--bg-tertiary, rgba(127, 127, 127, 0.14));
  color: var(--text-secondary, var(--text-muted));
}
.grid {
  display: grid;
  grid-template-columns: repeat(2, 1fr);
  gap: 16px;
}
.card-header h2 {
  font-size: 13px;
  text-transform: uppercase;
  letter-spacing: 0.06em;
  color: var(--text-secondary, var(--text-muted));
}
.kv {
  display: flex;
  justify-content: space-between;
  padding: 8px 0;
  border-bottom: 1px solid var(--border-primary);
  font-size: 14px;
}
.kv .k {
  color: var(--text-muted);
}
.kv .v {
  font-weight: 500;
}
.mono {
  font-family: var(--font-mono, monospace);
  font-size: 12px;
}
.copy-btn {
  margin-top: 14px;
}
.prose {
  margin: 0 0 12px;
  line-height: 1.6;
  font-size: 14px;
  color: var(--text-secondary, var(--text-muted));
}
.prose:last-child {
  margin-bottom: 0;
}
.prose strong {
  color: var(--text-primary);
}
.link-list {
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.link-row {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 9px 8px;
  border-radius: 8px;
  text-decoration: none;
  color: var(--text-primary);
  font-size: 14px;
}
.link-row:hover {
  background: var(--bg-tertiary, rgba(127, 127, 127, 0.08));
}
.link-row .ext {
  margin-left: auto;
  font-size: 13px;
  color: var(--text-muted);
}
.ecosystem-card,
.components-card {
  grid-column: 1 / -1;
}
.components-card .card-header { display: flex; align-items: baseline; justify-content: space-between; gap: 12px; flex-wrap: wrap; }
.table-wrap { overflow-x: auto; }
.components { width: 100%; border-collapse: collapse; font-size: 14px; }
.components th {
  text-align: left;
  font-size: 11px;
  font-weight: 600;
  text-transform: uppercase;
  letter-spacing: 0.06em;
  color: var(--text-muted);
  padding: 0 12px 10px 0;
}
.components td { padding: 10px 12px 10px 0; border-top: 1px solid var(--border-primary); vertical-align: middle; }
.components .right { text-align: right; padding-right: 0; }
.comp-name { font-weight: 600; }
.text-xs { font-size: 12px; }
.stab-stable { background: var(--success-50); color: var(--success-600); }
.stab-beta { background: var(--warning-50); color: var(--warning-600); }
.stab-preview { background: var(--bg-tertiary); color: var(--text-secondary); }
.status::before { content: ''; display: inline-block; width: 7px; height: 7px; border-radius: 50%; margin-right: 6px; background: currentColor; }
.st-on { color: var(--success-600); }
.st-off { color: var(--text-muted); }
.st-enterprise { color: var(--primary-500); }
.changes-link { font-size: 13px; white-space: nowrap; }
.ecosystem {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(220px, 1fr));
  gap: 8px;
}
.eco-item {
  display: flex;
  align-items: center;
  gap: 12px;
  padding: 12px;
  border-radius: 10px;
  border: 1px solid var(--border-primary);
  text-decoration: none;
  color: var(--text-primary);
}
.eco-item:hover {
  border-color: var(--accent, #6366f1);
}
.eco-icon {
  font-size: 22px;
  color: var(--accent, #6366f1);
}
.eco-text {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}
.eco-name {
  font-weight: 600;
  font-size: 14px;
}
.eco-name .ext {
  font-size: 12px;
  color: var(--text-muted);
}
.eco-desc {
  font-size: 12px;
  color: var(--text-muted);
}
.legal {
  text-align: center;
  margin: 28px 0 8px;
  font-size: 12px;
  color: var(--text-muted);
}
@media (max-width: 720px) {
  .grid {
    grid-template-columns: 1fr;
  }
}
</style>
