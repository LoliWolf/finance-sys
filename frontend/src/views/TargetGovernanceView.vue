<script setup lang="ts">
import { computed, onMounted, ref, watch } from 'vue'
import { CheckCheck, EyeOff, RefreshCw, RotateCcw, Search, Sparkles, Undo2 } from 'lucide-vue-next'
import { api } from '../api/client'
import type { TargetCandidate, TargetDecisionRequest, TargetDecisionResponse, TargetGovernanceOverview, TargetGroup, TargetSuggestion } from '../api/types'
import PageHeader from '../components/PageHeader.vue'
import StatePanel from '../components/StatePanel.vue'
import { formatDateTime, formatNumber } from '../utils/format'

const PAGE_SIZE = 80
const suggestionLabels: Record<TargetSuggestion, string> = { RESOLVABLE: '现在已能识别', UNIQUE: '唯一匹配', CANDIDATES: '需人工确认', NONE: '无候选' }
const basisLabels: Record<TargetCandidate['basis'], string> = { NAME: '同名', ALIAS: '别名', CODE: '代码', NAME_PREFIX: '名称开头', NAME_SUFFIX: '名称结尾', NAME_CONTAINS: '字面相近', ETF_MANAGER: '指数+基金公司', ETF_INDEX: '跟踪指数', SECTOR: '板块', SEARCH: '手动搜索' }
const decisionLabels = { ALIAS: '已映射', SUPPLEMENTED: '已排队补分析', NON_TARGET: '非标的' } as const
const assetLabels: Record<string, string> = { STOCK: 'A 股', ETF: 'ETF', SECTOR: '板块', HK_STOCK: '港股' }

const overview = ref<TargetGovernanceOverview | null>(null)
const loading = ref(true)
const error = ref('')
const days = ref(14)
const status = ref<'pending' | 'decided' | 'all'>('pending')
const suggestion = ref<'' | TargetSuggestion>('')
const keyword = ref('')
const page = ref(0)
const chosen = ref(new Map<string, TargetCandidate>())
const searchingFor = ref('')
const searchQuery = ref('')
const searchResults = ref<TargetCandidate[]>([])
const submitting = ref(false)
const outcome = ref<TargetDecisionResponse | null>(null)
const outcomeError = ref('')

async function load() {
  loading.value = true
  error.value = ''
  try {
    overview.value = await api.targetGovernance({ days: days.value })
  } catch (cause) {
    error.value = cause instanceof Error ? cause.message : '标的治理加载失败'
  } finally {
    loading.value = false
  }
}
onMounted(load)

const filtered = computed(() => {
  const text = keyword.value.trim().toLowerCase()
  return (overview.value?.groups || []).filter((group) => {
    if (status.value === 'pending' && group.decision) return false
    if (status.value === 'decided' && !group.decision) return false
    if (suggestion.value && group.suggestion !== suggestion.value) return false
    return !text || group.raw_target.toLowerCase().includes(text) || group.candidates.some((candidate) => candidate.name.includes(text) || candidate.ts_code.toLowerCase().includes(text))
  })
})
watch(filtered, () => { page.value = 0 })
const visible = computed(() => filtered.value.slice(page.value * PAGE_SIZE, (page.value + 1) * PAGE_SIZE))
const pageCount = computed(() => Math.max(1, Math.ceil(filtered.value.length / PAGE_SIZE)))
const pendingMentions = computed(() => (overview.value?.groups || []).filter((group) => !group.decision).reduce((total, group) => total + group.mentions, 0))
const oneStep = computed(() => filtered.value.filter((group) => !group.decision && (group.suggestion === 'UNIQUE' || group.suggestion === 'RESOLVABLE')))
// The bulk action lists every proposal first: a unique start of a name can
// still be another company (京东 is not 京东方Ａ), so the operator unticks those.
const reviewing = ref(false)
const reviewSkipped = ref(new Set<string>())
const reviewChecked = computed(() => oneStep.value.filter((group) => !reviewSkipped.value.has(group.normalized_target)))
function toggleReview(group: TargetGroup) {
  const next = new Set(reviewSkipped.value)
  if (next.has(group.normalized_target)) next.delete(group.normalized_target)
  else next.add(group.normalized_target)
  reviewSkipped.value = next
}
function openReview() {
  reviewSkipped.value = new Set()
  reviewing.value = true
}

function choice(group: TargetGroup) {
  return chosen.value.get(group.normalized_target) || (group.suggestion === 'NONE' ? undefined : group.candidates[0])
}
function choose(group: TargetGroup, candidate: TargetCandidate) {
  const next = new Map(chosen.value)
  next.set(group.normalized_target, candidate)
  chosen.value = next
}

async function search() {
  const query = searchQuery.value.trim()
  searchResults.value = query ? (await api.searchTargetSecurities(query)).items : []
}
function openSearch(group: TargetGroup) {
  searchingFor.value = searchingFor.value === group.normalized_target ? '' : group.normalized_target
  searchQuery.value = group.raw_target.replace(/etf.*$/i, '')
  searchResults.value = []
}

// Resolves true when the decisions were saved.
async function decide(items: TargetDecisionRequest['items'], message: string) {
  if (!items.length || !window.confirm(message)) return false
  submitting.value = true
  outcome.value = null
  outcomeError.value = ''
  try {
    let documents = 0
    let applied = 0
    const skipped: TargetDecisionResponse['skipped'] = []
    let runID: number | undefined
    for (let start = 0; start < items.length; start += 500) {
      const response = await api.decideTargets({ items: items.slice(start, start + 500) })
      documents += response.documents
      applied += response.applied
      skipped.push(...response.skipped)
      runID = response.supplement_run_id ?? runID
    }
    outcome.value = { applied, skipped, documents, supplement_run_id: runID }
    await load()
    return true
  } catch (cause) {
    outcomeError.value = cause instanceof Error ? cause.message : '提交失败'
    return false
  } finally {
    submitting.value = false
  }
}

function mapOne(group: TargetGroup) {
  const candidate = choice(group)
  if (!candidate) return
  const action = group.suggestion === 'RESOLVABLE' && candidate.basis !== 'SEARCH' && candidate.security_master_id === group.candidates[0]?.security_master_id ? 'SUPPLEMENTED' : 'ALIAS'
  const text = action === 'SUPPLEMENTED'
    ? `「${group.raw_target}」现在已能识别为 ${candidate.name}，为 ${group.documents} 篇文章排队补分析？`
    : `把「${group.raw_target}」映射为 ${candidate.name} ${candidate.ts_code}，并为 ${group.documents} 篇文章排队补分析？`
  void decide([{ normalized_target: group.normalized_target, action, security_master_id: action === 'ALIAS' ? candidate.security_master_id : undefined }], text)
}
function markNonTarget(group: TargetGroup) {
  void decide([{ normalized_target: group.normalized_target, action: 'NON_TARGET' }], `把「${group.raw_target}」标记为非标的并隐藏？`)
}
function reset(group: TargetGroup) {
  const text = group.decision?.decision === 'ALIAS' ? `撤销「${group.raw_target}」→ ${group.decision.security_name} 的映射？之后的分析不再用它，已补出的推荐保留。` : `撤销「${group.raw_target}」的处理？`
  void decide([{ normalized_target: group.normalized_target, action: 'RESET' }], text)
}
function applyOneStep() {
  const groups = reviewChecked.value
  const items = groups.map((group) => group.suggestion === 'RESOLVABLE'
    ? { normalized_target: group.normalized_target, action: 'SUPPLEMENTED' as const }
    : { normalized_target: group.normalized_target, action: 'ALIAS' as const, security_master_id: group.candidates[0].security_master_id })
  const documents = groups.reduce((total, group) => total + group.documents, 0)
  void decide(items, `处理勾选的 ${items.length} 个名字（涉及约 ${documents} 篇文章）：唯一匹配建立别名，全部排队补分析。确认？`).then((saved) => { if (saved) reviewing.value = false })
}
</script>

<template>
  <div>
    <PageHeader
      eyebrow="Target governance"
      title="那些没能落到标的上的名字"
      description="近期分析里写了、但没能对应到可追踪证券的名字，按出现次数排列。确认映射会建立全局别名（之后的分析直接识别），并为涉及的文章排队补分析：只补这些缺口，不改已有推荐。宽泛的主题词标记为非标的后隐藏。"
    >
      <template #actions>
        <button class="button" type="button" :disabled="loading" @click="load"><RefreshCw :size="16" :class="{ spin: loading }" />刷新</button>
      </template>
    </PageHeader>

    <p v-if="error" class="error-banner">{{ error }}</p>
    <template v-if="overview">
      <section class="filter-bar">
        <div class="field"><label>最近</label><div class="segmented"><button v-for="value in [7, 14, 30]" :key="value" type="button" :class="{ active: days === value }" @click="days = value; load()">{{ value }} 天</button></div></div>
        <div class="field"><label>状态</label><select v-model="status"><option value="pending">待处理</option><option value="decided">已处理</option><option value="all">全部</option></select></div>
        <div class="field"><label>建议</label><select v-model="suggestion" data-testid="suggestion-filter"><option value="">全部</option><option v-for="(label, key) in suggestionLabels" :key="key" :value="key">{{ label }}</option></select></div>
        <div class="field grow"><label>名字或标的</label><input v-model="keyword" type="search" placeholder="搜索名字、候选标的或代码" /></div>
      </section>

      <section class="batch-bar">
        <strong>{{ formatNumber(filtered.length, 0) }} 个名字</strong>
        <span class="muted">待处理共 {{ formatNumber(pendingMentions, 0) }} 次提及 · 统计自 {{ overview.since }}</span>
        <button class="button primary" type="button" :disabled="!oneStep.length || submitting" data-testid="apply-unique" @click="openReview"><CheckCheck :size="16" />批量处理 {{ oneStep.length }} 个唯一项</button>
      </section>
      <section v-if="reviewing" class="panel review-panel" data-testid="unique-review">
        <header class="panel-header">
          <div><h2>逐条核对后再处理</h2><p>名字开头唯一匹配也可能是另一家公司（如“京东”不是京东方）。取消勾选不对的，其余建立别名并排队补分析；“现在已能识别”的只补分析。</p></div>
          <button class="button" type="button" @click="reviewing = false">取消</button>
        </header>
        <ul class="review-list">
          <li v-for="group in oneStep" :key="group.normalized_target">
            <label><input type="checkbox" :checked="!reviewSkipped.has(group.normalized_target)" @change="toggleReview(group)" />
              <strong>{{ group.raw_target }}</strong> → {{ group.candidates[0].name }} <small class="muted">{{ group.candidates[0].ts_code }} · {{ basisLabels[group.candidates[0].basis] }} · {{ group.mentions }} 次 / {{ group.documents }} 篇</small></label>
          </li>
        </ul>
        <footer class="pager">
          <span class="muted">已勾选 {{ reviewChecked.length }} / {{ oneStep.length }}</span>
          <button class="button primary" type="button" :disabled="!reviewChecked.length || submitting" data-testid="confirm-review" @click="applyOneStep">处理勾选的 {{ reviewChecked.length }} 个</button>
        </footer>
      </section>
      <p v-if="outcomeError" class="error-banner">{{ outcomeError }}</p>
      <div v-if="outcome" class="notice-banner" data-testid="decision-outcome">
        <span>已处理 {{ outcome.applied }} 个名字<template v-if="outcome.supplement_run_id">，{{ outcome.documents }} 篇文章已排队补分析（任务 #{{ outcome.supplement_run_id }}）</template>。</span>
        <span v-for="skip in outcome.skipped" :key="skip.normalized_target" class="return-value negative">跳过「{{ skip.normalized_target }}」：{{ skip.reason }}</span>
      </div>

      <article class="panel">
        <div class="table-wrap">
          <table class="data-table governance-table">
            <thead><tr><th>名字</th><th>提及 / 文章</th><th>建议</th><th>候选标的</th><th>处理</th></tr></thead>
            <tbody>
              <tr v-for="group in visible" :key="group.normalized_target">
                <td><strong>{{ group.raw_target }}</strong><br /><small class="muted">{{ group.target_kind }} · {{ group.reason_code }}</small></td>
                <td>{{ group.mentions }} <small class="muted">/ {{ group.documents }} 篇</small></td>
                <td>
                  <span v-if="group.decision" class="category-chip recommended">{{ decisionLabels[group.decision.decision] }}<template v-if="group.decision.decision === 'ALIAS'"> → {{ group.decision.security_name }}</template></span>
                  <span v-else class="category-chip" :class="{ never_recommended: group.suggestion === 'NONE' }">{{ suggestionLabels[group.suggestion] }}</span>
                </td>
                <td>
                  <div class="candidate-list">
                    <button v-for="candidate in group.candidates" :key="candidate.security_master_id" type="button" class="candidate-chip" :class="{ active: choice(group)?.security_master_id === candidate.security_master_id }" :disabled="!!group.decision" @click="choose(group, candidate)">
                      {{ candidate.name }} <small>{{ candidate.ts_code }} · {{ assetLabels[candidate.asset_type] || candidate.asset_type }} · {{ basisLabels[candidate.basis] }}</small>
                    </button>
                    <button v-if="choice(group)?.basis === 'SEARCH'" type="button" class="candidate-chip active">{{ choice(group)?.name }} <small>{{ choice(group)?.ts_code }} · 手动搜索</small></button>
                    <button v-if="!group.decision" type="button" class="link-button" @click="openSearch(group)"><Search :size="12" />{{ searchingFor === group.normalized_target ? '收起' : '手动选择' }}</button>
                  </div>
                  <div v-if="searchingFor === group.normalized_target" class="candidate-search">
                    <input v-model="searchQuery" type="search" placeholder="名称或代码" @keyup.enter="search" />
                    <button class="button" type="button" @click="search">搜索</button>
                    <button v-for="candidate in searchResults" :key="candidate.security_master_id" type="button" class="candidate-chip" @click="choose(group, candidate); searchingFor = ''">{{ candidate.name }} <small>{{ candidate.ts_code }} · {{ assetLabels[candidate.asset_type] || candidate.asset_type }}</small></button>
                  </div>
                </td>
                <td class="governance-actions">
                  <template v-if="!group.decision">
                    <button class="button primary" type="button" :disabled="!choice(group) || submitting" @click="mapOne(group)"><Sparkles :size="14" />{{ group.suggestion === 'RESOLVABLE' && choice(group)?.basis !== 'SEARCH' ? '补分析' : '映射并补分析' }}</button>
                    <button class="button" type="button" :disabled="submitting" @click="markNonTarget(group)"><EyeOff :size="14" />非标的</button>
                  </template>
                  <button v-else class="button" type="button" :disabled="submitting" @click="reset(group)"><Undo2 :size="14" />撤销</button>
                </td>
              </tr>
              <tr v-if="!visible.length"><td colspan="5" class="muted">当前筛选没有名字。</td></tr>
            </tbody>
          </table>
        </div>
        <footer class="pager">
          <span class="muted">第 {{ page + 1 }} / {{ pageCount }} 页</span>
          <button class="button" type="button" :disabled="page === 0" @click="page--">上一页</button>
          <button class="button" type="button" :disabled="page + 1 >= pageCount" @click="page++">下一页</button>
        </footer>
      </article>

      <article class="panel operations-log">
        <header class="panel-header"><div><h2>补分析任务</h2><p>每次提交排一个任务，两篇并行地重跑分析，只补缺口；补出推荐的文章随后重算表现。</p></div><RotateCcw :size="18" /></header>
        <div class="table-wrap">
          <table class="data-table">
            <thead><tr><th>任务</th><th>状态</th><th>排队</th><th>结束</th><th>结果</th></tr></thead>
            <tbody>
              <tr v-for="run in overview.supplements" :key="run.id">
                <td>#{{ run.id }}</td>
                <td>{{ run.status }}</td>
                <td>{{ formatDateTime(run.queued_at) }}</td>
                <td>{{ run.finished_at ? formatDateTime(run.finished_at) : '—' }}</td>
                <td><template v-if="run.output">{{ run.output.documents }} 篇：补出 {{ run.output.supplemented }} 篇（{{ run.output.added }} 个标的），未变 {{ run.output.unchanged }}，失败 {{ run.output.failed }}</template><span v-if="run.error" class="return-value negative"> {{ run.error }}</span></td>
              </tr>
              <tr v-if="!overview.supplements.length"><td colspan="5" class="muted">还没有补分析任务。</td></tr>
            </tbody>
          </table>
        </div>
      </article>
    </template>
    <StatePanel v-else-if="!error" :loading="loading" />
  </div>
</template>
