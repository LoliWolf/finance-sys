<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { Ban, ExternalLink, RefreshCw, Search, UserX } from 'lucide-vue-next'
import { api } from '../api/client'
import type { BloggerBlacklistResponse, BloggerCategory, BloggerReport, BloggerReportRow, BloggerReportSource } from '../api/types'
import BloggerPoolPanel from '../components/BloggerPoolPanel.vue'
import MetricCard from '../components/MetricCard.vue'
import PageHeader from '../components/PageHeader.vue'
import StatePanel from '../components/StatePanel.vue'
import { formatDateTime, formatNumber } from '../utils/format'

const PAGE_SIZE = 100
const sourceLabels: Record<BloggerReportSource, string> = { ths: '同花顺', eastmoney: '东方财富', xueqiu: '雪球', openlist: 'OpenList' }
const categoryLabels: Record<BloggerCategory, string> = { NEVER_RECOMMENDED: '从未出推荐', RECOMMENDED: '有推荐', UNANALYZED: '未分析成功', NO_DOCS: '暂无文章' }

const report = ref<BloggerReport | null>(null)
const loading = ref(true)
const error = ref('')
const source = ref<'' | BloggerReportSource>('')
const category = ref<'' | BloggerCategory>('')
const subscription = ref<'' | 'enabled' | 'disabled' | 'none'>('')
const minDocs = ref(0)
const keyword = ref('')
const hideBlacklisted = ref(false)
const sortBy = ref<'docs' | 'last' | 'followers' | 'pending'>('docs')
const page = ref(0)
const selected = ref(new Set<string>())
const reason = ref('FinanceSys 博主报表：从未产生推荐')
const submitting = ref(false)
const outcome = ref<BloggerBlacklistResponse | null>(null)
const outcomeError = ref('')

const keyOf = (row: BloggerReportRow) => `${row.source}|${row.user_id}`

async function load() {
  loading.value = true
  error.value = ''
  try {
    report.value = await api.bloggerReport()
    const present = new Set(report.value.rows.filter((row) => row.blacklistable).map(keyOf))
    selected.value = new Set([...selected.value].filter((key) => present.has(key)))
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : '博主报表加载失败'
  } finally {
    loading.value = false
  }
}
// The pool tab is linkable as ?tab=pool (the pool alerts point there); the
// report reads all three desks, so it only loads once its tab is opened.
type Tab = 'report' | 'pool'
const tab = ref<Tab>(new URLSearchParams(window.location.search).get('tab') === 'pool' ? 'pool' : 'report')
function openTab(next: Tab) {
  tab.value = next
  const url = new URL(window.location.href)
  if (next === 'pool') url.searchParams.set('tab', 'pool')
  else url.searchParams.delete('tab')
  window.history.replaceState(window.history.state, '', url)
  if (next === 'report' && !report.value && !loading.value) void load()
}
onMounted(() => {
  if (tab.value === 'report') void load()
  else loading.value = false
})

const filtered = computed(() => {
  const text = keyword.value.trim().toLowerCase()
  const rows = (report.value?.rows || []).filter((row) => {
    if (source.value && row.source !== source.value) return false
    if (category.value && row.category !== category.value) return false
    if (row.docs < (minDocs.value || 0)) return false
    if (hideBlacklisted.value && row.blacklisted) return false
    if (subscription.value === 'enabled' && !(row.subscribed && row.enabled)) return false
    if (subscription.value === 'disabled' && !(row.subscribed && !row.enabled)) return false
    if (subscription.value === 'none' && row.subscribed) return false
    return !text || row.name.toLowerCase().includes(text) || row.user_id.includes(text)
  })
  const key = (row: BloggerReportRow) => ({ docs: row.docs, last: row.last_article_date || '', followers: row.followers_count ?? -1, pending: row.pending_count })[sortBy.value]
  return [...rows].sort((left, right) => {
    const a = key(left)
    const b = key(right)
    if (a !== b) return a > b ? -1 : 1
    return keyOf(left) < keyOf(right) ? -1 : 1
  })
})
watch(filtered, () => { page.value = 0 })
const pageCount = computed(() => Math.max(1, Math.ceil(filtered.value.length / PAGE_SIZE)))
const visible = computed(() => filtered.value.slice(page.value * PAGE_SIZE, (page.value + 1) * PAGE_SIZE))

const totals = computed(() => {
  const rows = report.value?.rows || []
  return {
    bloggers: rows.filter((row) => row.source !== 'openlist').length,
    never: rows.filter((row) => row.category === 'NEVER_RECOMMENDED' && row.source !== 'openlist').length,
    neverListed: rows.filter((row) => row.category === 'NEVER_RECOMMENDED' && row.blacklisted).length,
    blacklisted: rows.filter((row) => row.blacklisted).length,
    openList: rows.filter((row) => row.source === 'openlist').length,
  }
})

function toggle(row: BloggerReportRow) {
  if (!row.blacklistable) return
  const next = new Set(selected.value)
  const key = keyOf(row)
  if (next.has(key)) next.delete(key)
  else next.add(key)
  selected.value = next
}
const skippedInFilter = computed(() => filtered.value.filter((row) => !row.blacklistable).length)
function selectFiltered() {
  const next = new Set(selected.value)
  for (const row of filtered.value) if (row.blacklistable) next.add(keyOf(row))
  selected.value = next
}
const selectedRows = computed(() => (report.value?.rows || []).filter((row) => selected.value.has(keyOf(row))))

async function blacklist() {
  const rows = selectedRows.value
  if (!rows.length || !reason.value.trim()) return
  const message = `确认拉黑 ${rows.length} 位博主？\n会在对应订阅台加入黑名单并停用订阅，他们尚未处理的帖子会被 ACK、不再分析。名单只能在订阅台移除。`
  if (!window.confirm(message)) return
  submitting.value = true
  outcome.value = null
  outcomeError.value = ''
  try {
    outcome.value = await api.blacklistBloggers({
      reason: reason.value.trim(),
      items: rows.map((row) => ({ source: row.source, user_id: row.user_id, screen_name: row.name })),
    })
    selected.value = new Set()
    await load()
  } catch (cause) {
    outcomeError.value = cause instanceof Error ? cause.message : '拉黑失败'
  } finally {
    submitting.value = false
  }
}
</script>

<template>
  <div>
    <PageHeader
      eyebrow="Blogger roster"
      :title="tab === 'pool' ? '博主池：谁该进来，谁该出去？' : '哪些博主一直写不出能追踪的推荐？'"
      :description="tab === 'pool'
        ? '候选先抽样准入，再试用一段时间，期满自动转正或退订；存量账号每周复审，只给淘汰建议。订阅和黑名单仍以三个订阅台为准。'
        : '按来源 + 平台账号统计每位博主在 FinanceSys 里的文章产出。“从未出推荐”与 12-12 报告同一口径：有已分析完成的文章，但没有任何文章产生候选计划或推荐事件。OpenList 作者只统计、不能拉黑。'"
    >
      <template #actions>
        <div class="segmented" role="tablist" aria-label="博主报表或博主池">
          <button type="button" role="tab" :class="{ active: tab === 'report' }" :aria-selected="tab === 'report'" data-testid="tab-report" @click="openTab('report')">博主报表</button>
          <button type="button" role="tab" :class="{ active: tab === 'pool' }" :aria-selected="tab === 'pool'" data-testid="tab-pool" @click="openTab('pool')">博主池</button>
        </div>
        <button v-if="tab === 'report'" class="button" type="button" :disabled="loading" @click="load"><RefreshCw :size="16" :class="{ spin: loading }" />刷新</button>
      </template>
    </PageHeader>

    <BloggerPoolPanel v-if="tab === 'pool'" />
    <template v-else>

    <p v-if="error" class="error-banner">{{ error }}</p>
    <template v-if="report">
      <section class="metric-grid" style="--metric-columns: 4">
        <MetricCard label="订阅台博主" :value="formatNumber(totals.bloggers, 0)" note="有文章或在订阅台登记" :icon="Search" tone="accent" />
        <MetricCard label="从未出推荐" :value="formatNumber(totals.never, 0)" :note="`其中 ${totals.neverListed} 位已在黑名单`" :icon="UserX" tone="negative" />
        <MetricCard label="已拉黑" :value="formatNumber(totals.blacklisted, 0)" note="三个订阅台合计" :icon="Ban" />
        <MetricCard label="OpenList 作者" :value="formatNumber(totals.openList, 0)" note="只统计，不可拉黑" :icon="Search" />
      </section>

      <section class="desk-strip">
        <span v-for="desk in report.desks" :key="desk.source" class="desk-chip" :class="{ down: !desk.reachable }" :title="desk.error || ''">
          {{ desk.label }} · {{ desk.reachable ? `${desk.subscriptions} 个订阅 / ${desk.blacklisted} 个黑名单` : '订阅台读取失败，订阅与黑名单状态缺失' }}
        </span>
        <span class="muted">生成于 {{ formatDateTime(report.generated_at) }}</span>
      </section>

      <section class="filter-bar">
        <div class="field"><label>来源</label><select v-model="source"><option value="">全部</option><option v-for="(label, key) in sourceLabels" :key="key" :value="key">{{ label }}</option></select></div>
        <div class="field"><label>类别</label><select v-model="category" data-testid="category-filter"><option value="">全部</option><option v-for="(label, key) in categoryLabels" :key="key" :value="key">{{ label }}</option></select></div>
        <div class="field"><label>订阅</label><select v-model="subscription"><option value="">全部</option><option value="enabled">启用</option><option value="disabled">停用</option><option value="none">未订阅</option></select></div>
        <div class="field"><label>最少文章</label><input v-model.number="minDocs" type="number" min="0" /></div>
        <div class="field"><label>排序</label><select v-model="sortBy"><option value="docs">文章数</option><option value="last">最近发文</option><option value="followers">粉丝</option><option value="pending">待处理帖子</option></select></div>
        <div class="field grow"><label>名字或账号</label><input v-model="keyword" type="search" placeholder="搜索名字或 UID" data-testid="report-search" /></div>
        <label class="check-field"><input v-model="hideBlacklisted" type="checkbox" />隐藏已拉黑</label>
      </section>

      <section class="batch-bar" data-testid="batch-bar">
        <strong>已选 {{ selected.size }} 位</strong>
        <button class="button" type="button" :disabled="!filtered.length" data-testid="select-filtered" @click="selectFiltered">全选当前筛选的 {{ filtered.length - skippedInFilter }} 位</button>
        <span v-if="skippedInFilter" class="muted">已跳过 {{ skippedInFilter }} 位 OpenList 作者或已拉黑博主</span>
        <button v-if="selected.size" class="button" type="button" @click="selected = new Set()">清空</button>
        <div class="field grow"><input v-model="reason" maxlength="255" placeholder="拉黑原因（会写进订阅台黑名单）" aria-label="拉黑原因" /></div>
        <button class="button danger" type="button" :disabled="!selected.size || !reason.trim() || submitting" data-testid="blacklist" @click="blacklist"><Ban :size="16" />拉黑所选</button>
      </section>
      <p v-if="outcomeError" class="error-banner">{{ outcomeError }}</p>
      <div v-if="outcome" class="notice-banner" data-testid="blacklist-outcome">
        <span v-for="result in outcome.results" :key="result.source">
          {{ result.label }}：<template v-if="!result.error || result.added || result.already_listed">新增 {{ result.added }}，已在名单 {{ result.already_listed }}，停用订阅 {{ result.disabled_subscriptions }}，ACK 待处理帖子 {{ result.acked_pending }}</template>
          <strong v-if="result.error" class="return-value negative"> {{ result.error }}</strong>
        </span>
      </div>

      <article class="panel">
        <div class="table-wrap">
          <table class="data-table blogger-report-table">
            <thead><tr><th></th><th>博主</th><th>来源</th><th>类别</th><th>文章 / 已分析</th><th>出推荐文章</th><th>推荐事件</th><th>含未识别</th><th>首篇 / 最近</th><th>粉丝</th><th>订阅</th><th>待处理</th><th>黑名单</th></tr></thead>
            <tbody>
              <tr v-for="row in visible" :key="keyOf(row)" :class="{ 'row-disabled': !row.blacklistable, selected: selected.has(keyOf(row)) }" @click="toggle(row)">
                <td><input type="checkbox" :checked="selected.has(keyOf(row))" :disabled="!row.blacklistable" :aria-label="`选择 ${row.name}`" @click.stop @change="toggle(row)" /></td>
                <td>
                  <strong>{{ row.name || '（无名）' }}</strong>
                  <a v-if="row.profile_url" :href="row.profile_url" target="_blank" rel="noreferrer" class="muted profile-link" @click.stop><ExternalLink :size="12" /></a>
                  <br /><small class="muted">{{ row.source === 'openlist' ? '按作者名统计' : row.user_id }}</small>
                </td>
                <td>{{ sourceLabels[row.source] }}</td>
                <td><span class="category-chip" :class="row.category.toLowerCase()">{{ categoryLabels[row.category] }}</span></td>
                <td>{{ row.docs }} <small class="muted">/ {{ row.analyzed_docs }}</small></td>
                <td>{{ row.recommended_docs }}</td>
                <td>{{ row.event_count }}</td>
                <td>{{ row.untrackable_docs }}</td>
                <td><small>{{ row.first_article_date?.slice(5) || '—' }} / {{ row.last_article_date?.slice(5) || '—' }}</small></td>
                <td>{{ row.followers_count === null ? '—' : formatNumber(row.followers_count, 0) }}</td>
                <td>{{ row.subscribed ? (row.enabled ? '启用' : '停用') : (row.source === 'openlist' ? '—' : '未订阅') }}</td>
                <td>{{ row.subscribed ? row.pending_count : '—' }}</td>
                <td><span v-if="row.blacklisted" class="return-value negative" :title="`${row.blacklist_reason || ''} ${row.blacklisted_at ? formatDateTime(row.blacklisted_at) : ''}`">已拉黑</span><span v-else class="muted">—</span></td>
              </tr>
              <tr v-if="!visible.length"><td colspan="13" class="muted">当前筛选没有博主。</td></tr>
            </tbody>
          </table>
        </div>
        <footer class="pager">
          <span class="muted">共 {{ filtered.length }} 位 · 第 {{ page + 1 }} / {{ pageCount }} 页</span>
          <button class="button" type="button" :disabled="page === 0" @click="page--">上一页</button>
          <button class="button" type="button" :disabled="page + 1 >= pageCount" @click="page++">下一页</button>
        </footer>
      </article>

      <article class="panel operations-log">
        <header class="panel-header"><div><h2>最近的拉黑记录</h2><p>从本页发出的拉黑，每位博主一行；黑名单本身保存在各订阅台。</p></div></header>
        <div class="table-wrap">
          <table class="data-table">
            <thead><tr><th>时间</th><th>来源</th><th>博主</th><th>原因</th><th>结果</th></tr></thead>
            <tbody>
              <tr v-for="operation in report.operations" :key="operation.id">
                <td>{{ formatDateTime(operation.created_at) }}</td>
                <td>{{ sourceLabels[operation.source] }}</td>
                <td>{{ operation.screen_name || '（无名）' }} <small class="muted">{{ operation.user_id }}</small></td>
                <td>{{ operation.reason }}</td>
                <td><span :class="operation.status === 'SUCCEEDED' ? 'return-value positive' : 'return-value negative'">{{ operation.status === 'SUCCEEDED' ? '已拉黑' : '失败' }}</span><small v-if="operation.error_message" class="muted"> {{ operation.error_message }}</small></td>
              </tr>
              <tr v-if="!report.operations.length"><td colspan="5" class="muted">还没有从本页拉黑过。</td></tr>
            </tbody>
          </table>
        </div>
      </article>
    </template>
    <StatePanel v-else-if="!error" :loading="loading" />
    </template>
  </div>
</template>
