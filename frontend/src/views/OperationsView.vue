<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { BellRing, Cpu, FolderSync, LoaderCircle, RefreshCw, RotateCcw, Server, Timer } from 'lucide-vue-next'
import { api } from '../api/client'
import type { OperationRun, OperationScheduleEntry, OperationsOverview } from '../api/types'
import MetricCard from '../components/MetricCard.vue'
import PageHeader from '../components/PageHeader.vue'
import StatePanel from '../components/StatePanel.vue'
import StatusBadge from '../components/StatusBadge.vue'
import { formatDateTime, formatNumber } from '../utils/format'

const REFRESH_MS = 60_000
const groupLabels: Record<string, string> = { market: '行情与评估', ingestion: '文档入库', notification: '推送', pool: '博主池' }
const weekdayLabels = ['', '周一', '周二', '周三', '周四', '周五', '周六', '周日']
const skipReasonLabels: Record<string, string> = {
  MISSED_THS_START_WINDOW: '错过启动分钟',
  MISSED_XUEQIU_START_WINDOW: '错过启动分钟',
  MISSED_EASTMONEY_START_WINDOW: '错过启动分钟',
  MISSED_OPENLIST_START_WINDOW: '错过启动分钟',
}

const overview = ref<OperationsOverview | null>(null)
const loading = ref(true)
const error = ref('')
const notice = ref('')
const days = ref(7)
const rerunning = ref<number | null>(null)
let timer: ReturnType<typeof setInterval> | undefined

const dayFormat = new Intl.DateTimeFormat('en-CA', { year: 'numeric', month: '2-digit', day: '2-digit' })
const clockFormat = new Intl.DateTimeFormat('en-GB', { hour: '2-digit', minute: '2-digit', hourCycle: 'h23' })
const dayOf = (value: string | Date) => dayFormat.format(new Date(value))

const today = computed(() => (overview.value ? dayOf(overview.value.generated_at) : ''))
const nowClock = computed(() => (overview.value ? clockFormat.format(new Date(overview.value.generated_at)) : ''))

const runsByType = computed(() => {
  const map = new Map<number, OperationRun[]>()
  for (const run of overview.value?.runs || []) {
    const list = map.get(run.task_type) || []
    list.push(run)
    map.set(run.task_type, list)
  }
  return map
})

// Scheduled runs are keyed by their date; manual runs by their queue time.
function runDay(run: OperationRun) {
  return run.manual ? dayOf(run.scheduled_at) : run.task_key
}

function todaysLatestRun(entry: OperationScheduleEntry) {
  return (runsByType.value.get(entry.task_type) || []).find((run) => runDay(run) === today.value)
}

function latestRun(entry: OperationScheduleEntry) {
  return (runsByType.value.get(entry.task_type) || [])[0]
}

function isActive(entry: OperationScheduleEntry) {
  return (runsByType.value.get(entry.task_type) || []).some((run) => run.status === 'QUEUED' || run.status === 'RUNNING')
}

type EntryState = 'run' | 'disabled' | 'offday' | 'waiting' | 'holding' | 'missing'

// ISO weekday (1 = Monday) of the overview's day.
const todayWeekday = computed(() => {
  if (!overview.value) return 0
  const weekday = new Date(`${today.value}T12:00:00`).getDay()
  return weekday === 0 ? 7 : weekday
})

function entryTime(entry: OperationScheduleEntry) {
  return entry.weekday ? `${weekdayLabels[entry.weekday]} ${entry.time}` : entry.time
}

function entryState(entry: OperationScheduleEntry): EntryState {
  if (todaysLatestRun(entry)) return 'run'
  if (!entry.enabled) return 'disabled'
  if (entry.weekday && entry.weekday !== todayWeekday.value) return 'offday'
  if (entry.time > nowClock.value) return 'waiting'
  const deadline = overview.value?.digest_deadline
  if (entry.group === 'notification' && deadline && nowClock.value < deadline) return 'holding'
  return 'missing'
}

const timeline = computed(() => (overview.value?.schedule || []).map((entry) => ({ entry, state: entryState(entry), run: todaysLatestRun(entry) })))

const tonight = computed(() => {
  const items = timeline.value.filter((item) => item.entry.enabled && item.state !== 'offday')
  return {
    total: items.length,
    done: items.filter((item) => item.run && ['SUCCEEDED', 'SKIPPED'].includes(item.run.status)).length,
    failed: items.filter((item) => item.run?.status === 'FAILED').length,
    running: items.filter((item) => item.run && ['QUEUED', 'RUNNING'].includes(item.run.status)).length,
    missing: items.filter((item) => item.state === 'missing').length,
  }
})

const desks = computed(() => (overview.value?.desks || []).filter((desk) => desk.enabled))
const pendingTotal = computed(() => desks.value.reduce((sum, desk) => sum + (desk.stats?.pending || 0), 0))
const reachableDesks = computed(() => desks.value.filter((desk) => desk.reachable).length)

const dayColumns = computed(() => {
  if (!overview.value) return []
  const end = new Date(overview.value.generated_at)
  return Array.from({ length: overview.value.days }, (_, index) => {
    const day = new Date(end)
    day.setDate(end.getDate() - (overview.value!.days - 1 - index))
    return dayOf(day)
  })
})

function scheduledRunOn(entry: OperationScheduleEntry, day: string) {
  return (runsByType.value.get(entry.task_type) || []).find((run) => !run.manual && run.task_key === day)
}

function manualRunsOn(entry: OperationScheduleEntry, day: string) {
  return (runsByType.value.get(entry.task_type) || []).filter((run) => run.manual && dayOf(run.scheduled_at) === day).length
}

const tradingDayByDate = computed(() => new Map((overview.value?.market_syncs || []).map((sync) => [sync.trade_date, sync.trading_day])))

function chips(run: OperationRun): { text: string; bad?: boolean }[] {
  const summary = run.summary || {}
  const count = (key: string) => Number(summary[key] ?? 0)
  if (summary.skip_reason) return [{ text: `跳过：${skipReasonLabels[String(summary.skip_reason)] || summary.skip_reason}` }]
  switch (run.task_type) {
    case 11:
    case 12:
    case 13:
      return [
        { text: `抓取 ${count('fetched')}` },
        { text: `成功 ${count('succeeded')}` },
        ...(count('failed') ? [{ text: `分析失败 ${count('failed')}`, bad: true }] : []),
        ...(count('not_stored') ? [{ text: `未入库 ${count('not_stored')}`, bad: true }] : []),
        { text: `ACK ${count('acked')}` },
      ]
    case 3:
      return [
        { text: `发现 ${count('discovered')}` },
        { text: `成功 ${count('succeeded')}` },
        ...(count('failed') ? [{ text: `失败 ${count('failed')}`, bad: true }] : []),
        { text: `已处理过 ${count('skipped')}` },
      ]
    case 1: {
      if (!summary.trade_date) return []
      const tradeDate = String(summary.trade_date)
      if (tradingDayByDate.value.get(tradeDate) === false) return [{ text: `${tradeDate} 非交易日` }]
      return [
        { text: `交易日 ${tradeDate}` },
        ...(summary.sync_status ? [{ text: summary.sync_status === 'FAILED' ? '同步失败' : `缺 ${count('missing')} 只`, bad: summary.sync_status === 'FAILED' }] : []),
      ]
    }
    case 2:
      return summary.evaluation_status ? [{ text: `${formatNumber(count('evaluated'), 0)} / ${formatNumber(count('target'), 0)} 条推荐` }] : []
    case 4:
      return [
        { text: `更新 ${formatNumber(count('upserted'), 0)} 条` },
        ...(count('hk_upserted') ? [{ text: `港股 ${formatNumber(count('hk_upserted'), 0)} 只` }] : []),
      ]
    case 17:
      return [
        { text: `跟踪 ${formatNumber(count('tracked'), 0)} 只` },
        ...(summary.latest_session ? [{ text: `行情至 ${summary.latest_session}` }] : []),
        ...(count('failed') ? [{ text: `失败 ${count('failed')}`, bad: true }] : []),
      ]
    case 14:
    case 15:
      return [{ text: summary.sent ? `已推送 ${count('items')} 条` : '没有新内容' }]
    default:
      return []
  }
}

function duration(seconds: number | null) {
  if (seconds === null || seconds === undefined) return ''
  if (seconds < 60) return `${seconds} 秒`
  const minutes = Math.floor(seconds / 60)
  if (minutes < 60) return `${minutes} 分钟`
  return `${Math.floor(minutes / 60)} 小时 ${minutes % 60} 分`
}

async function load() {
  try {
    overview.value = await api.operationsOverview({ days: days.value })
    error.value = ''
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : '运行监控加载失败'
  } finally {
    loading.value = false
  }
}

async function changeDays(value: number) {
  days.value = value
  loading.value = true
  await load()
}

async function rerun(entry: OperationScheduleEntry, run: OperationRun) {
  if (!window.confirm(`确定重跑「${entry.label}」吗？会新建一个手动任务，立即排队执行。`)) return
  rerunning.value = run.id
  notice.value = ''
  error.value = ''
  try {
    const result = await api.rerunTaskRun(run.id)
    notice.value = `已排队：${entry.label}（任务 #${result.task_run_id}），稍后刷新可看到进度。`
    await load()
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : '重跑失败'
  } finally {
    rerunning.value = null
  }
}

onMounted(async () => {
  await load()
  timer = setInterval(load, REFRESH_MS)
})

onBeforeUnmount(() => {
  if (timer) clearInterval(timer)
})
</script>

<template>
  <div class="ops-page">
    <PageHeader
      eyebrow="Operations monitor"
      title="夜里发生的每件事，早上都能对上账。"
      description="定时任务、各来源入库、订阅台队列、OpenList 上游与运维告警放在一处；页面每分钟自动刷新，失败的任务可以直接重跑。"
    >
      <template #actions>
        <div class="segmented" role="group" aria-label="统计天数">
          <button v-for="value in [7, 14, 30]" :key="value" type="button" :class="{ active: days === value }" @click="changeDays(value)">{{ value }} 天</button>
        </div>
        <button class="button" type="button" data-testid="ops-refresh" @click="load"><RefreshCw :size="15" />刷新</button>
      </template>
    </PageHeader>

    <div v-if="error" class="error-banner">{{ error }}</div>
    <div v-if="notice" class="success-banner">{{ notice }}</div>

    <StatePanel v-if="loading && !overview" loading />
    <template v-else-if="overview">
      <section class="metric-grid" style="--metric-columns: 4">
        <MetricCard label="全局分析并发" :icon="Cpu" :value="`${overview.llm_pool.in_use} / ${overview.llm_pool.capacity}`"
          :note="`排队 ${overview.llm_pool.waiting} 篇 · 起跑限速 ${overview.llm_max_qps}/秒`" :tone="overview.llm_pool.waiting ? 'accent' : 'default'" />
        <MetricCard label="今夜任务" :icon="Timer" :value="`${tonight.done} / ${tonight.total}`"
          :note="`失败 ${tonight.failed} · 运行中 ${tonight.running} · 未启动 ${tonight.missing}`" :tone="tonight.failed || tonight.missing ? 'negative' : 'default'" />
        <MetricCard label="订阅台待消费" :icon="Server" :value="formatNumber(pendingTotal, 0)"
          :note="`${reachableDesks} / ${desks.length} 个订阅台在线`" :tone="reachableDesks < desks.length ? 'negative' : 'default'" />
        <MetricCard label="OpenList 上游" :icon="FolderSync" :value="overview.openlist.latest_date || '—'"
          :note="overview.openlist.error ? '目录读取失败' : overview.openlist.behind ? `缺 ${overview.openlist.expected_date} 的目录` : `${overview.openlist.latest_file_count} 个文件`"
          :tone="overview.openlist.error || overview.openlist.behind ? 'negative' : 'default'" />
      </section>

      <section class="content-grid">
        <article class="panel span-7">
          <header class="panel-header">
            <div>
              <h2>今夜时间线</h2>
              <p>{{ today }} · 截至 {{ nowClock }}<template v-if="overview.digest_deadline">；推送到点后会等当天入库跑完，最晚 {{ overview.digest_deadline }}</template></p>
            </div>
          </header>
          <ol class="ops-timeline" data-testid="ops-timeline">
            <li v-for="item in timeline" :key="item.entry.key" class="ops-step" :class="`is-${item.state}`">
              <span class="ops-time">{{ entryTime(item.entry) }}</span>
              <div class="ops-step-body">
                <h3>
                  {{ item.entry.label }}
                  <span class="ops-group">{{ groupLabels[item.entry.group] }}</span>
                  <StatusBadge v-if="item.run" :status="item.run.status" />
                  <span v-else-if="item.state === 'disabled'" class="ops-chip">未启用</span>
                  <span v-else-if="item.state === 'offday'" class="ops-chip">今天不跑</span>
                  <span v-else-if="item.state === 'waiting'" class="ops-chip">等待启动</span>
                  <span v-else-if="item.state === 'holding'" class="ops-chip">等入库完成</span>
                  <span v-else class="ops-chip is-bad">今天没有启动</span>
                  <span v-if="item.run?.manual" class="ops-chip">手动重跑</span>
                </h3>
                <p v-if="item.run">
                  {{ item.run.started_at ? `开始 ${formatDateTime(item.run.started_at)}` : '排队中' }}
                  <template v-if="item.run.finished_at"> · 结束 {{ formatDateTime(item.run.finished_at) }} · 用时 {{ duration(item.run.duration_seconds) }}</template>
                </p>
                <div v-if="item.run && chips(item.run).length" class="ops-chips">
                  <span v-for="chip in chips(item.run)" :key="chip.text" class="ops-chip" :class="{ 'is-bad': chip.bad }">{{ chip.text }}</span>
                </div>
                <div v-if="item.run?.error" class="ops-error">{{ item.run.error }}</div>
                <div v-else-if="item.run?.summary?.first_error" class="ops-error">{{ item.run.summary.first_error }}</div>
              </div>
              <button
                v-if="item.entry.rerunnable && latestRun(item.entry)"
                class="button ops-rerun"
                type="button"
                :data-testid="`rerun-${item.entry.key}`"
                :disabled="isActive(item.entry) || rerunning !== null"
                :title="isActive(item.entry) ? '已有一次运行在排队或执行中' : `按最近一次（#${latestRun(item.entry)!.id}）的参数重跑`"
                @click="rerun(item.entry, latestRun(item.entry)!)"
              >
                <LoaderCircle v-if="rerunning === latestRun(item.entry)!.id" class="spin" :size="14" /><RotateCcw v-else :size="14" />重跑
              </button>
            </li>
          </ol>
        </article>

        <article class="panel span-5">
          <header class="panel-header"><div><h2>订阅台与上游</h2><p>FinanceSys 直接探测的实时状态。</p></div><Server :size="18" /></header>
          <div class="ops-cards">
            <div v-for="desk in desks" :key="desk.source" class="ops-card" :class="{ 'is-down': !desk.reachable }">
              <div class="ops-card-head"><strong>{{ desk.label }}订阅台</strong><StatusBadge :status="desk.reachable ? 'SUCCEEDED' : 'FAILED'" /></div>
              <template v-if="desk.stats">
                <p class="ops-card-value">{{ formatNumber(desk.stats.pending, 0) }} <small>篇待消费</small></p>
                <p class="muted">启用 {{ desk.stats.enabled }} / {{ desk.stats.subscriptions }} 个订阅 · 最近巡检 {{ formatDateTime(desk.stats.last_run_at) }}</p>
              </template>
              <p v-else class="ops-error">{{ desk.error || '没有返回统计' }}</p>
            </div>
            <div class="ops-card" :class="{ 'is-down': overview.openlist.behind || overview.openlist.error }">
              <div class="ops-card-head"><strong>OpenList 上游</strong><StatusBadge :status="overview.openlist.error || overview.openlist.behind ? 'FAILED' : 'SUCCEEDED'" /></div>
              <template v-if="!overview.openlist.enabled"><p class="muted">未启用</p></template>
              <p v-else-if="overview.openlist.error" class="ops-error">{{ overview.openlist.error }}</p>
              <template v-else>
                <p class="ops-card-value">{{ overview.openlist.latest_date }} <small>最新目录</small></p>
                <p class="muted">{{ overview.openlist.latest_file_count }} 个文件 · 应到 {{ overview.openlist.expected_date }}{{ overview.openlist.behind ? '，尚未出现' : '' }}</p>
              </template>
            </div>
          </div>
        </article>

        <article class="panel span-12">
          <header class="panel-header"><div><h2>近 {{ overview.days }} 天运行记录</h2><p>每格是当天的定时运行；角标是当天的手动重跑次数。</p></div></header>
          <div class="table-wrap">
            <table class="data-table ops-grid" data-testid="ops-grid">
              <thead><tr><th>任务</th><th v-for="day in dayColumns" :key="day">{{ day.slice(5) }}</th></tr></thead>
              <tbody>
                <tr v-for="entry in overview.schedule" :key="entry.key">
                  <td><strong>{{ entry.label }}</strong><br /><small class="muted">{{ entryTime(entry) }}</small></td>
                  <td v-for="day in dayColumns" :key="day">
                    <span
                      class="ops-cell"
                      :class="`ops-cell-${(scheduledRunOn(entry, day)?.status || 'none').toLowerCase()}`"
                      :title="scheduledRunOn(entry, day) ? `${scheduledRunOn(entry, day)!.status} · ${scheduledRunOn(entry, day)!.error || ''}` : '没有运行记录'"
                    >
                      <sup v-if="manualRunsOn(entry, day)">{{ manualRunsOn(entry, day) }}</sup>
                    </span>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </article>

        <article class="panel span-7">
          <header class="panel-header"><div><h2>各来源每日入库</h2><p>按入库日期统计：入库篇数，其中产生推荐、失败与仍在处理的篇数。</p></div></header>
          <div class="table-wrap">
            <table class="data-table">
              <thead><tr><th>日期</th><th v-for="source in overview.sources" :key="source.source">{{ source.label }}</th></tr></thead>
              <tbody>
                <tr v-for="(day, index) in overview.sources[0]?.days || []" :key="day.date">
                  <td>{{ day.date.slice(5) }}</td>
                  <td v-for="source in overview.sources" :key="source.source">
                    <strong>{{ formatNumber(source.days[index].discovered, 0) }}</strong>
                    <small class="muted"> 荐 {{ source.days[index].planned }}</small>
                    <small v-if="source.days[index].failed" class="ops-bad"> · 败 {{ source.days[index].failed }}</small>
                    <small v-if="source.days[index].in_progress" class="muted"> · 处理中 {{ source.days[index].in_progress }}</small>
                  </td>
                </tr>
              </tbody>
            </table>
          </div>
        </article>

        <article class="panel span-5">
          <header class="panel-header">
            <div><h2>运维告警</h2><p>{{ overview.alerts_enabled ? `推送到 ntfy 主题 ${overview.alert_topic}` : '告警未启用' }}</p></div>
            <BellRing :size="18" />
          </header>
          <div v-if="overview.alerts.length" class="ops-alerts">
            <div v-for="alert in overview.alerts" :key="alert.id" class="ops-alert">
              <div class="ops-card-head"><strong>{{ alert.title }}</strong><small class="muted">{{ formatDateTime(alert.detected_at) }}</small></div>
              <p>{{ alert.body }}</p>
              <small v-if="alert.status !== 'SENT'" class="ops-bad">推送{{ alert.status === 'FAILED' ? '失败' : '中' }}{{ alert.error ? `：${alert.error}` : '' }}</small>
            </div>
          </div>
          <StatePanel v-else title="暂无告警" description="出现任务失败、未启动、订阅台连不上或 OpenList 断档时会记录在这里。" />
        </article>

        <article class="panel span-6">
          <header class="panel-header"><div><h2>行情同步</h2><p>非交易日没有日线属正常；交易日每天会缺几百只停牌股或场外代码。</p></div></header>
          <div class="table-wrap">
            <table class="data-table">
              <thead><tr><th>交易日</th><th>状态</th><th>缺失</th><th>写入</th><th>完成</th></tr></thead>
              <tbody>
                <tr v-for="sync in overview.market_syncs" :key="sync.id">
                  <td>{{ sync.trade_date }}<small v-if="!sync.trading_day" class="muted"> 非交易日</small></td>
                  <td><StatusBadge :status="sync.status" /></td>
                  <td>{{ formatNumber(sync.missing_count, 0) }}</td>
                  <td>{{ formatNumber(sync.upserted_count, 0) }}</td>
                  <td>{{ formatDateTime(sync.finished_at) }}</td>
                </tr>
              </tbody>
            </table>
          </div>
        </article>

        <article class="panel span-6">
          <header class="panel-header"><div><h2>表现评估</h2><p>每晚评估还有窗口未出结果的推荐。</p></div></header>
          <div class="table-wrap">
            <table class="data-table">
              <thead><tr><th>任务</th><th>状态</th><th>进度</th><th>未到期</th><th>行情不全</th><th>完成</th></tr></thead>
              <tbody>
                <tr v-for="run in overview.evaluation_runs" :key="run.id">
                  <td>#{{ run.id }}<br /><small class="muted">{{ run.run_type }}</small></td>
                  <td><StatusBadge :status="run.status" /></td>
                  <td>{{ formatNumber(run.evaluated_event_count, 0) }} / {{ formatNumber(run.target_event_count, 0) }}</td>
                  <td>{{ formatNumber(run.pending_count, 0) }}</td>
                  <td>{{ formatNumber(run.incomplete_count, 0) }}</td>
                  <td>{{ formatDateTime(run.finished_at) }}</td>
                </tr>
              </tbody>
            </table>
          </div>
        </article>
      </section>
    </template>
  </div>
</template>
