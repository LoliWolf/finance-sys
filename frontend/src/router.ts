import { createRouter, createWebHistory } from 'vue-router'

const router = createRouter({
  history: createWebHistory(),
  scrollBehavior: () => ({ top: 0 }),
  routes: [
    {
      path: '/',
      name: 'dashboard',
      component: () => import('./views/DashboardView.vue'),
      meta: { eyebrow: 'Market intelligence', title: '博主表现总览' },
    },
    {
      path: '/bloggers/:id',
      name: 'blogger-detail',
      component: () => import('./views/BloggerDetailView.vue'),
      meta: { eyebrow: 'Blogger profile', title: '博主研究档案' },
    },
    {
      path: '/recommendations',
      name: 'recommendations',
      component: () => import('./views/RecommendationsView.vue'),
      meta: { eyebrow: 'Evidence ledger', title: '推荐表现明细' },
    },
    {
      path: '/recommendations/:id',
      name: 'recommendation-detail',
      component: () => import('./views/RecommendationDetailView.vue'),
      meta: { eyebrow: 'Recommendation trace', title: '单条推荐复盘' },
    },
    {
      path: '/document-reports',
      name: 'document-reports',
      component: () => import('./views/DocumentReportsView.vue'),
      meta: { eyebrow: 'Document archive', title: '文档报告' },
    },
    {
      path: '/document-reports/:id',
      name: 'document-report-detail',
      component: () => import('./views/DocumentReportDetailView.vue'),
      meta: { eyebrow: 'Document dossier', title: '单篇文档追踪报告' },
    },
    {
      path: '/securities',
      name: 'securities',
      component: () => import('./views/SecuritiesView.vue'),
      meta: { eyebrow: 'Security lens', title: '标的热度与表现' },
    },
    {
      path: '/workbench',
      name: 'workbench',
      component: () => import('./views/WorkbenchView.vue'),
      meta: { eyebrow: 'Research operations', title: '分析工作台' },
    },
    {
      path: '/simulation-trading',
      name: 'simulation-trading',
      component: () => import('./views/SimulationTradingView.vue'),
      meta: { eyebrow: 'Paper trading ledger', title: '模拟交易' },
    },
    {
      path: '/operations',
      name: 'operations',
      component: () => import('./views/OperationsView.vue'),
      meta: { eyebrow: 'Operations monitor', title: '运行监控' },
    },
    {
      path: '/signals',
      name: 'signals',
      component: () => import('./views/SignalsView.vue'),
      meta: { eyebrow: 'Signal lab', title: '信号回测' },
    },
    {
      path: '/sentiment',
      name: 'sentiment',
      component: () => import('./views/SentimentView.vue'),
      meta: { eyebrow: 'Crowd sentiment', title: '市场情绪' },
    },
    {
      path: '/blogger-report',
      name: 'blogger-report',
      component: () => import('./views/BloggerReportView.vue'),
      meta: { eyebrow: 'Blogger roster', title: '博主报表' },
    },
    {
      path: '/target-governance',
      name: 'target-governance',
      component: () => import('./views/TargetGovernanceView.vue'),
      meta: { eyebrow: 'Target governance', title: '标的治理' },
    },
  ],
})

export default router
