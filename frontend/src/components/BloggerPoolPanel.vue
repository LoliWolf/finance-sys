<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { ChevronDown, ChevronRight, Play, RefreshCw, UserPlus } from 'lucide-vue-next'
import { api } from '../api/client'
import type { PoolAccount, PoolAction, PoolActionResponse, PoolEvaluation, PoolOverview, PoolPollingSource, PoolRunKind, PoolSource, PoolStatus } from '../api/types'
import PoolSamples from './PoolSamples.vue'
import StatePanel from './StatePanel.vue'
import { formatDate, formatDateTime, formatInterval, formatNumber, formatPercent } from '../utils/format'

type Group = 'proposals' | 'trials' | 'candidates' | 'recent' | 'notes'

const statusLabels: Record<PoolStatus, string> = {
  CANDIDATE: '候选', VERIFYING: '验证中', TRIAL: '试用', ACTIVE: '正式', REJECTED: '未过准入', DROPPED: '试用未过', UNSUBSCRIBED: '已退订', BLACKLISTED: '已拉黑',
}
const funnel: PoolStatus[] = ['CANDIDATE', 'VERIFYING', 'TRIAL', 'ACTIVE', 'REJECTED', 'DROPPED', 'UNSUBSCRIBED', 'BLACKLISTED']
const ruleLabels: Record<string, string> = {
  INACTIVE: '长期不发文', NEVER_RECOMMENDED: '从未出推荐', POOR_WIN_RATE: '表现差', REPORT_HEAVY: '多为研报/资讯',
  TRIAL_PASSED: '达标', TRIAL_NO_ARTICLES: '试用期没发文', TRIAL_NO_RECOMMENDATION: '试用期没出推荐', TRIAL_REPORT_HEAVY: '多为研报转贴', TRIAL_POOR_WIN_RATE: '试用期表现差',
  LOW_FOLLOWERS: '粉丝不足', NO_RECENT_ARTICLES: '近期没发文', NO_RECOMMENDATION: '样本没出推荐', NO_BASELINE: '首轮同步没完成', SUBSCRIBE_FAILED: '订阅失败',
  ADMITTED: '通过准入', DISCOVERED: '发现任务', MANUAL_ADD: '手动加入', LEGACY_IMPORT: '存量导入', BLACKLISTED: '订阅台黑名单',
  DESK_DISABLED: '订阅台暂停', DESK_REMOVED: '订阅台删除', DESK_ENABLED: '订阅台恢复', DESK_SUBSCRIBED: '订阅台直接订阅',
  OPERATOR: '手动操作', OPERATOR_DISMISSED: '手动忽略', RESOLVED: '不再触发',
}
const actionLabels: Record<string, string> = {
  IMPORT: '导入', ADD_CANDIDATE: '加入候选', VERIFY: '开始验证', RETRY: '重试', ADMIT: '开始试用', REJECT: '拒绝', PROMOTE: '转正', DROP: '试用退订',
  PROPOSE: '提出建议', UNSUBSCRIBE: '退订', BLACKLIST: '拉黑', DISMISS: '撤回建议', RESTORE: '重新试用', DESK_SYNC: '订阅台变更',
}
const originLabels: Record<string, string> = { LEGACY: '存量', DISCOVERY: '发现', MANUAL: '手动' }
const runLabels: Record<PoolRunKind, string> = { discovery: '发现候选', admission: '准入验证', trial: '试用评估', review: '复审', polling: '巡检优先级' }
const weekdays = ['', '周一', '周二', '周三', '周四', '周五', '周六', '周日']

const overview = ref<PoolOverview | null>(null)
const loading = ref(true)
const error = ref('')
const busy = ref(false)
const notice = ref('')
const reason = ref('')
const selections = ref<Record<Group, Set<number>>>({ proposals: new Set(), trials: new Set(), candidates: new Set(), recent: new Set(), notes: new Set() })
const expanded = ref(new Set<number>())
const candidateSource = ref<PoolSource>('ths')
const candidateText = ref('')
const candidateNote = ref('')

async function load() {
  loading.value = true
  error.value = ''
  try {
    overview.value = await api.bloggerPool()
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : '博主池加载失败'
  } finally {
    loading.value = false
  }
}
onMounted(load)

const schedule = computed(() => {
  const value = overview.value?.schedule
  if (!value) return ''
  const clock = (hour: number, minute: number) => `${String(hour).padStart(2, '0')}:${String(minute).padStart(2, '0')}`
  const parts = [
    value.discovery.enabled ? `${weekdays[value.discovery.weekday]} ${clock(value.discovery.hour, value.discovery.minute)} 发现候选` : '',
    value.admission.enabled ? `每天 ${clock(value.admission.hour, value.admission.minute)} 准入` : '',
    value.trial.enabled ? `每天 ${clock(value.trial.hour, value.trial.minute)} 试用评估` : '',
    value.review.enabled ? `${weekdays[value.review.weekday]} ${clock(value.review.hour, value.review.minute)} 复审` : '',
    value.polling.enabled ? `每天 ${clock(value.polling.hour, value.polling.minute)} 巡检优先级` : '',
  ].filter(Boolean)
  return parts.length ? parts.join(' · ') : '定时任务未开启，可手动运行'
})

// The latest successful poll-priority run, per desk (runs come newest first).
const polling = computed(() => {
  const run = overview.value?.runs.find((item) => item.kind === 'polling' && item.status === 'SUCCEEDED')
  const sources = (run?.output?.sources ?? []) as PoolPollingSource[]
  return new Map(sources.filter((item) => !item.skipped).map((item) => [item.source, item]))
})

function toggle(group: Group, id: number) {
  const next = new Set(selections.value[group])
  if (next.has(id)) next.delete(id)
  else next.add(id)
  selections.value = { ...selections.value, [group]: next }
}
function selectAll(group: Group, rows: PoolAccount[]) {
  selections.value = { ...selections.value, [group]: new Set(rows.map((row) => row.id)) }
}
function clear(group: Group) {
  selections.value = { ...selections.value, [group]: new Set() }
}
function toggleSamples(id: number) {
  const next = new Set(expanded.value)
  if (next.has(id)) next.delete(id)
  else next.add(id)
  expanded.value = next
}

function summarize(result: PoolActionResponse) {
  const failed = result.items.filter((item) => !item.ok)
  const parts = [`${result.items.length - failed.length} 个成功`]
  if (failed.length) parts.push(`${failed.length} 个失败：${failed.map((item) => `${item.screen_name || item.user_id}（${item.error}）`).join('；')}`)
  return parts.join('，')
}

async function act(group: Group, action: PoolAction, question: string) {
  const ids = [...selections.value[group]]
  if (!ids.length || !window.confirm(question.replace('{n}', String(ids.length)))) return
  busy.value = true
  notice.value = ''
  try {
    notice.value = summarize(await api.poolAction(action, ids, reason.value.trim()))
    clear(group)
    await load()
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : '操作失败'
  } finally {
    busy.value = false
  }
}

async function sync() {
  busy.value = true
  notice.value = ''
  try {
    const result = await api.syncBloggerPool()
    notice.value = result.sources.map((source) => source.reachable
      ? `${source.label}：订阅中 ${source.enabled}，导入 ${source.imported}，新增 ${source.added}，变更 ${source.changed}`
      : `${source.label}：${source.error || '不可用'}`).join('；')
    await load()
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : '同步失败'
  } finally {
    busy.value = false
  }
}

async function run(kind: PoolRunKind) {
  if (!window.confirm(`现在运行一次「${runLabels[kind]}」？`)) return
  busy.value = true
  notice.value = ''
  try {
    const queued = await api.runBloggerPool(kind)
    notice.value = `已排队「${runLabels[kind]}」（任务 #${queued.task_run_id}），跑完后点刷新查看结果。`
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : '排队失败'
  } finally {
    busy.value = false
  }
}

// One account per line: the platform user id, optionally followed by a name.
const candidateItems = computed(() => candidateText.value.split(/\n+/).map((line) => line.trim()).filter(Boolean).map((line) => {
  const [userID, ...name] = line.split(/\s+/)
  return { source: candidateSource.value, user_id: userID, screen_name: name.join(' ') }
}))
const invalidCandidates = computed(() => candidateItems.value.filter((item) => !/^\d+$/.test(item.user_id)))

async function addCandidates() {
  if (!candidateItems.value.length || invalidCandidates.value.length) return
  busy.value = true
  notice.value = ''
  try {
    const result = await api.addPoolCandidates(candidateItems.value, candidateNote.value.trim())
    const added = result.items.filter((item) => item.added).length
    const skipped = result.items.filter((item) => !item.added).map((item) => `${item.user_id}：${item.message}`)
    notice.value = `加入候选 ${added} 个${skipped.length ? `；跳过 ${skipped.join('；')}` : ''}`
    candidateText.value = ''
    await load()
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : '添加失败'
  } finally {
    busy.value = false
  }
}

function ruleLabel(rule?: string) {
  return rule ? ruleLabels[rule] || rule : ''
}
function daysLeft(account: PoolAccount) {
  if (!account.trial_ends_at) return '—'
  const days = Math.ceil((new Date(account.trial_ends_at).getTime() - Date.now()) / 86400000)
  return days > 0 ? `剩 ${days} 天` : '已到期，待评估'
}
function articles(evaluation?: PoolEvaluation) {
  if (!evaluation) return '—'
  return `${evaluation.docs} 篇 · 出推荐 ${evaluation.recommended_docs} · 已评估 ${evaluation.evaluated_articles}`
}
function winRate(evaluation?: PoolEvaluation) {
  if (!evaluation || evaluation.win_rate === null) return '—'
  return `${formatPercent(evaluation.win_rate, 0)}（${formatInterval(evaluation.win_rate_lower, evaluation.win_rate_upper)}）`
}
function reportShare(evaluation?: PoolEvaluation) {
  if (!evaluation || evaluation.report_share === null) return '—'
  return `${formatPercent(evaluation.report_share, 0)}（${evaluation.report_events}/${evaluation.labelled_events}）`
}
function verdict(evaluation?: PoolEvaluation) {
  const hit = evaluation?.rules?.[0]
  return hit ? `${ruleLabel(hit.rule)}：${hit.reason}` : ''
}
function recentActions(account: PoolAccount): Array<{ action: PoolAction; label: string }> {
  switch (account.status) {
    case 'REJECTED': return [{ action: 'retrial', label: '直接试用' }, { action: 'requeue', label: '重新验证' }]
    case 'DROPPED': return [{ action: 'promote', label: '恢复为正式' }, { action: 'retrial', label: '重新试用' }]
    case 'UNSUBSCRIBED': return [{ action: 'promote', label: '恢复为正式' }]
    case 'ACTIVE': return account.origin === 'LEGACY' ? [] : [{ action: 'retrial', label: '退回试用' }]
    default: return []
  }
}
async function actOne(account: PoolAccount, action: PoolAction, label: string) {
  if (!window.confirm(`对 ${account.screen_name || account.user_id}「${label}」？`)) return
  busy.value = true
  notice.value = ''
  try {
    notice.value = summarize(await api.poolAction(action, [account.id], reason.value.trim()))
    await load()
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : '操作失败'
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div class="pool-panel">
    <p v-if="error" class="error-banner">{{ error }}</p>
    <template v-if="overview">
      <p v-if="!overview.enabled" class="error-banner">博主池未开启（Nacos blogger_pool.enabled）。下面是上次留下的数据。</p>
      <section class="pool-toolbar">
        <div>
          <strong>同花顺、东方财富、雪球的博主池</strong>
          <p class="muted">试用账号的推荐照常入库和评估，但不进多人共识和高胜率博主推送，转正后才算。存量淘汰只出建议，确认后才执行。{{ schedule }}</p>
        </div>
        <div class="pool-toolbar-actions">
          <button class="button" type="button" :disabled="busy || loading" @click="load"><RefreshCw :size="15" :class="{ spin: loading }" />刷新</button>
          <button class="button" type="button" :disabled="busy || !overview.enabled" data-testid="pool-sync" @click="sync">同步订阅台</button>
          <button v-for="kind in (['discovery', 'admission', 'trial', 'review', 'polling'] as PoolRunKind[])" :key="kind" class="button" type="button" :disabled="busy || !overview.enabled" @click="run(kind)"><Play :size="14" />{{ runLabels[kind] }}</button>
        </div>
      </section>
      <div v-if="notice" class="notice-banner" data-testid="pool-notice">{{ notice }}</div>

      <section class="pool-funnel">
        <article v-for="source in overview.sources" :key="source.source" class="pool-funnel-card" :class="{ below: source.below_target }">
          <header>
            <strong>{{ source.label }}</strong>
            <span>在池 {{ source.in_pool }}<template v-if="source.target"> / 目标 {{ source.target }}</template></span>
          </header>
          <ul>
            <li v-for="status in funnel" :key="status" :class="status.toLowerCase()"><span>{{ statusLabels[status] }}</span><b>{{ source.counts[status] || 0 }}</b></li>
          </ul>
          <small v-if="polling.get(source.source)" class="muted" data-testid="pool-polling" title="订阅台巡检跟不上时，高频、标准、低频按 4:2:1 分配巡检次数">
            巡检：高频 {{ polling.get(source.source)?.high }} · 标准 {{ polling.get(source.source)?.normal }} · 低频 {{ polling.get(source.source)?.low }}
          </small>
          <small v-if="source.below_target" class="return-value negative">低于目标，发现任务会多找候选</small>
        </article>
      </section>

      <div class="field pool-reason"><input v-model="reason" maxlength="255" placeholder="操作备注（可不填；拉黑时会写进订阅台黑名单原因）" aria-label="操作备注" /></div>

      <article class="panel pool-section" data-testid="pool-proposals">
        <header class="panel-header">
          <div><h2>淘汰建议 · {{ overview.proposals.length }}</h2><p>每周复审给出，勾选后确认才会退订或拉黑；忽略后 {{ overview.settings.review.snooze_days }} 天内不再提。</p></div>
          <div class="pool-batch">
            <button class="button" type="button" :disabled="!overview.proposals.length" @click="selectAll('proposals', overview.proposals)">全选</button>
            <button class="button danger" type="button" :disabled="busy || !selections.proposals.size" data-testid="pool-confirm" @click="act('proposals', 'confirm', '按建议处理所选的 {n} 个账号？退订会暂停订阅，拉黑会写入订阅台黑名单。')">确认所选 {{ selections.proposals.size }}</button>
            <button class="button" type="button" :disabled="busy || !selections.proposals.size" @click="act('proposals', 'dismiss', '忽略所选的 {n} 条建议？')">忽略</button>
          </div>
        </header>
        <div class="table-wrap">
          <table class="data-table pool-table">
            <thead><tr><th></th><th>博主</th><th>来源</th><th>建议</th><th>依据</th><th>近期文章</th><th>文章胜率（95%）</th><th>研报占比</th><th>最近发文</th></tr></thead>
            <tbody>
              <tr v-for="account in overview.proposals" :key="account.id" :class="{ selected: selections.proposals.has(account.id) }" @click="toggle('proposals', account.id)">
                <td><input type="checkbox" :checked="selections.proposals.has(account.id)" :aria-label="`选择 ${account.screen_name}`" @click.stop @change="toggle('proposals', account.id)" /></td>
                <td><strong>{{ account.screen_name || '（无名）' }}</strong><br /><small class="muted">{{ account.user_id }} · {{ originLabels[account.origin] }}</small></td>
                <td>{{ account.source_label }}</td>
                <td><span class="category-chip" :class="account.proposal_action === 'BLACKLIST' ? 'never_recommended' : ''">{{ account.proposal_action === 'BLACKLIST' ? '拉黑' : '退订' }} · {{ ruleLabel(account.proposal_rule) }}</span></td>
                <td class="pool-reason-cell">{{ account.proposal_reason }}</td>
                <td><small>{{ articles(account.evaluation) }}</small></td>
                <td><small>{{ winRate(account.evaluation) }}</small></td>
                <td><small>{{ reportShare(account.evaluation) }}</small></td>
                <td><small>{{ account.evaluation?.last_article_date || '无' }}</small></td>
              </tr>
              <tr v-if="!overview.proposals.length"><td colspan="9" class="muted">没有待确认的建议。</td></tr>
            </tbody>
          </table>
        </div>
      </article>

      <article class="panel pool-section" data-testid="pool-trials">
        <header class="panel-header">
          <div><h2>试用中 · {{ overview.trials.length }}</h2><p>试用 {{ overview.settings.trial.days }} 天：至少 {{ overview.settings.trial.min_recommended_docs }} 篇出推荐、研报占比低于 {{ formatPercent(overview.settings.trial.max_report_share, 0) }}，已评估满 {{ overview.settings.trial.min_evaluated_articles }} 篇时胜率上限不低于全池中位数，才转正。</p></div>
          <div class="pool-batch">
            <button class="button" type="button" :disabled="busy || !selections.trials.size" @click="act('trials', 'promote', '提前把所选的 {n} 个账号转为正式？它们的推荐从现在起进推送。')">提前转正</button>
            <button class="button danger" type="button" :disabled="busy || !selections.trials.size" @click="act('trials', 'drop', '终止所选 {n} 个账号的试用并暂停订阅？')">终止试用</button>
          </div>
        </header>
        <div class="table-wrap">
          <table class="data-table pool-table">
            <thead><tr><th></th><th>博主</th><th>来源</th><th>开始 / 期限</th><th>试用期文章</th><th>文章胜率（95%）</th><th>研报占比</th><th>按现在的数据</th></tr></thead>
            <tbody>
              <tr v-for="account in overview.trials" :key="account.id" :class="{ selected: selections.trials.has(account.id) }" @click="toggle('trials', account.id)">
                <td><input type="checkbox" :checked="selections.trials.has(account.id)" :aria-label="`选择 ${account.screen_name}`" @click.stop @change="toggle('trials', account.id)" /></td>
                <td><strong>{{ account.screen_name || '（无名）' }}</strong><br /><small class="muted">{{ account.user_id }} · {{ originLabels[account.origin] }}</small></td>
                <td>{{ account.source_label }}</td>
                <td><small>{{ formatDate(account.trial_started_at) }} · {{ daysLeft(account) }}</small></td>
                <td><small>{{ articles(account.evaluation) }}</small></td>
                <td><small>{{ winRate(account.evaluation) }}</small></td>
                <td><small>{{ reportShare(account.evaluation) }}</small></td>
                <td class="pool-reason-cell"><small>{{ verdict(account.evaluation) || '还没评估' }}</small></td>
              </tr>
              <tr v-if="!overview.trials.length"><td colspan="8" class="muted">没有试用中的账号。</td></tr>
            </tbody>
          </table>
        </div>
      </article>

      <article class="panel pool-section" data-testid="pool-candidates">
        <header class="panel-header">
          <div><h2>候选与准入 · {{ overview.candidates.length }}</h2><p>粉丝不少于 {{ overview.settings.admission.min_followers }}，近 {{ overview.settings.admission.sample_lookback_days }} 天最新 {{ overview.settings.admission.sample_articles }} 篇原创帖里有一篇分析出推荐就开始试用；每台每天最多验证 {{ overview.settings.admission.daily_limit_per_source }} 个。</p></div>
          <div class="pool-batch">
            <button class="button" type="button" :disabled="busy || !selections.candidates.size" @click="act('candidates', 'reject', '不验证所选的 {n} 个候选？')">移出候选</button>
          </div>
        </header>
        <div class="pool-add">
          <div class="field"><label>来源</label><select v-model="candidateSource"><option value="ths">同花顺</option><option value="eastmoney">东方财富</option><option value="xueqiu">雪球</option></select></div>
          <div class="field grow"><label>账号（每行一个 UID，可在后面空格写名字）</label><textarea v-model="candidateText" rows="2" placeholder="839457105 某某短线" data-testid="pool-candidate-input"></textarea></div>
          <div class="field"><label>备注</label><input v-model="candidateNote" maxlength="200" placeholder="来自哪里" /></div>
          <button class="button" type="button" :disabled="busy || !candidateItems.length || invalidCandidates.length > 0" data-testid="pool-add-candidates" @click="addCandidates"><UserPlus :size="15" />加入候选</button>
          <small v-if="invalidCandidates.length" class="return-value negative">UID 只能是数字：{{ invalidCandidates.map((item) => item.user_id).join('、') }}</small>
        </div>
        <div class="table-wrap">
          <table class="data-table pool-table">
            <thead><tr><th></th><th>博主</th><th>来源</th><th>状态</th><th>粉丝</th><th>来路</th><th>样本</th></tr></thead>
            <tbody>
              <template v-for="account in overview.candidates" :key="account.id">
                <tr :class="{ selected: selections.candidates.has(account.id) }" @click="toggle('candidates', account.id)">
                  <td><input type="checkbox" :checked="selections.candidates.has(account.id)" :aria-label="`选择 ${account.screen_name || account.user_id}`" @click.stop @change="toggle('candidates', account.id)" /></td>
                  <td><strong>{{ account.screen_name || '（待订阅后获取名字）' }}</strong><br /><small class="muted">{{ account.user_id }}</small></td>
                  <td>{{ account.source_label }}</td>
                  <td><span class="category-chip">{{ statusLabels[account.status] }}</span><br /><small class="muted">{{ account.status_reason }}</small></td>
                  <td>{{ account.followers_count === null ? '—' : formatNumber(account.followers_count, 0) }}</td>
                  <td><small class="muted">{{ account.discovered_via || originLabels[account.origin] }}</small></td>
                  <td>
                    <button v-if="account.samples?.length" class="pool-link" type="button" @click.stop="toggleSamples(account.id)"><component :is="expanded.has(account.id) ? ChevronDown : ChevronRight" :size="13" />{{ account.samples.length }} 篇</button>
                    <span v-else class="muted">—</span>
                  </td>
                </tr>
                <tr v-if="expanded.has(account.id)" class="pool-samples"><td></td><td colspan="6"><PoolSamples :samples="account.samples || []" /></td></tr>
              </template>
              <tr v-if="!overview.candidates.length"><td colspan="7" class="muted">没有等待准入的候选。</td></tr>
            </tbody>
          </table>
        </div>
      </article>

      <article class="panel pool-section" data-testid="pool-recent">
        <header class="panel-header"><div><h2>近 30 天的变动 · {{ overview.recent.length }}</h2><p>准入未过、试用未过、退订、拉黑和转正的账号；自动的决定都能在这里撤回。</p></div></header>
        <div class="table-wrap">
          <table class="data-table pool-table">
            <thead><tr><th>博主</th><th>来源</th><th>现在</th><th>原因</th><th>时间</th><th>样本</th><th></th></tr></thead>
            <tbody>
              <template v-for="account in overview.recent" :key="account.id">
                <tr>
                  <td><strong>{{ account.screen_name || '（无名）' }}</strong><br /><small class="muted">{{ account.user_id }} · {{ originLabels[account.origin] }}</small></td>
                  <td>{{ account.source_label }}</td>
                  <td><span class="category-chip" :class="account.status === 'ACTIVE' ? 'recommended' : ''">{{ statusLabels[account.status] }}</span><small v-if="account.reject_until" class="muted"><br />冷却到 {{ formatDate(account.reject_until) }}</small></td>
                  <td class="pool-reason-cell"><small>{{ account.status_reason }}</small></td>
                  <td><small>{{ formatDateTime(account.status_changed_at) }}</small></td>
                  <td>
                    <button v-if="account.samples?.length" class="pool-link" type="button" @click="toggleSamples(account.id)"><component :is="expanded.has(account.id) ? ChevronDown : ChevronRight" :size="13" />{{ account.samples.length }} 篇</button>
                    <span v-else class="muted">—</span>
                  </td>
                  <td class="pool-row-actions"><button v-for="item in recentActions(account)" :key="item.action" class="button" type="button" :disabled="busy" @click="actOne(account, item.action, item.label)">{{ item.label }}</button></td>
                </tr>
                <tr v-if="expanded.has(account.id)" class="pool-samples"><td colspan="7"><PoolSamples :samples="account.samples || []" /></td></tr>
              </template>
              <tr v-if="!overview.recent.length"><td colspan="7" class="muted">近 30 天没有变动。</td></tr>
            </tbody>
          </table>
        </div>
      </article>

      <article v-if="overview.notes.length" class="panel pool-section" data-testid="pool-notes">
        <header class="panel-header">
          <div><h2>标签：多为研报/资讯清单 · {{ overview.notes.length }}</h2><p>推荐里研报和资讯清单占比高的正式账号，只打标签，要不要退订由你决定。</p></div>
          <div class="pool-batch"><button class="button danger" type="button" :disabled="busy || !selections.notes.size" @click="act('notes', 'unsubscribe', '退订所选的 {n} 个账号？')">退订所选</button></div>
        </header>
        <div class="table-wrap">
          <table class="data-table pool-table">
            <thead><tr><th></th><th>博主</th><th>来源</th><th>研报占比</th><th>近期文章</th><th>文章胜率（95%）</th></tr></thead>
            <tbody>
              <tr v-for="account in overview.notes" :key="account.id" :class="{ selected: selections.notes.has(account.id) }" @click="toggle('notes', account.id)">
                <td><input type="checkbox" :checked="selections.notes.has(account.id)" :aria-label="`选择 ${account.screen_name}`" @click.stop @change="toggle('notes', account.id)" /></td>
                <td><strong>{{ account.screen_name || '（无名）' }}</strong><br /><small class="muted">{{ account.user_id }}</small></td>
                <td>{{ account.source_label }}</td>
                <td>{{ reportShare(account.evaluation) }}</td>
                <td><small>{{ articles(account.evaluation) }}</small></td>
                <td><small>{{ winRate(account.evaluation) }}</small></td>
              </tr>
            </tbody>
          </table>
        </div>
      </article>

      <section class="pool-logs">
        <article class="panel">
          <header class="panel-header"><div><h2>决策记录</h2><p>最近 100 条（不含首次导入）。</p></div></header>
          <div class="table-wrap">
            <table class="data-table">
              <thead><tr><th>时间</th><th>博主</th><th>动作</th><th>规则</th><th>原因</th><th>谁</th></tr></thead>
              <tbody>
                <tr v-for="decision in overview.decisions" :key="decision.id">
                  <td><small>{{ formatDateTime(decision.created_at) }}</small></td>
                  <td>{{ decision.screen_name || decision.user_id }} <small class="muted">{{ statusLabels[decision.account_status] }}</small></td>
                  <td>{{ actionLabels[decision.action] || decision.action }}</td>
                  <td><small>{{ ruleLabel(decision.rule) }}</small></td>
                  <td class="pool-reason-cell"><small>{{ decision.reason }}</small><small v-if="decision.desk_error" class="return-value negative"> {{ decision.desk_error }}</small></td>
                  <td><small class="muted">{{ { system: '系统', operator: '手动', desk: '订阅台' }[decision.decided_by] || decision.decided_by }}</small></td>
                </tr>
                <tr v-if="!overview.decisions.length"><td colspan="6" class="muted">还没有记录。</td></tr>
              </tbody>
            </table>
          </div>
        </article>
        <article class="panel">
          <header class="panel-header"><div><h2>任务</h2><p>近 30 天的博主池任务。</p></div></header>
          <div class="table-wrap">
            <table class="data-table">
              <thead><tr><th>任务</th><th>状态</th><th>计划</th><th>结束</th></tr></thead>
              <tbody>
                <tr v-for="item in overview.runs" :key="item.id">
                  <td>{{ runLabels[item.kind] || item.kind }}<small v-if="item.manual" class="muted"> 手动</small></td>
                  <td><span :class="item.status === 'FAILED' ? 'return-value negative' : ''" :title="item.error || ''">{{ item.status }}</span></td>
                  <td><small>{{ formatDateTime(item.scheduled_at) }}</small></td>
                  <td><small>{{ item.finished_at ? formatDateTime(item.finished_at) : '—' }}</small></td>
                </tr>
                <tr v-if="!overview.runs.length"><td colspan="4" class="muted">还没有运行过。</td></tr>
              </tbody>
            </table>
          </div>
        </article>
      </section>
    </template>
    <StatePanel v-else-if="!error" :loading="loading" />
  </div>
</template>

