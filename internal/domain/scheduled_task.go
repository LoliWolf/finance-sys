package domain

import "strconv"

// ScheduledTaskType is persisted as its numeric value in scheduled_task_runs.
// Existing values must never be renumbered; append new task types instead.
type ScheduledTaskType uint16

const (
	ScheduledTaskTypeStockDailyPreviousDay  ScheduledTaskType = 1
	ScheduledTaskTypeEvaluationRecent       ScheduledTaskType = 2
	ScheduledTaskTypeOpenListDocuments      ScheduledTaskType = 3
	ScheduledTaskTypeSecurityMasterRefresh  ScheduledTaskType = 4
	ScheduledTaskTypeTradingPreopenDecision ScheduledTaskType = 5
	ScheduledTaskTypeTradingExitMonitor     ScheduledTaskType = 6
	ScheduledTaskTypeTradingReconciliation  ScheduledTaskType = 7
	ScheduledTaskTypeTradingEODSnapshot     ScheduledTaskType = 8
	ScheduledTaskTypeTradingPreflight       ScheduledTaskType = 9
	ScheduledTaskTypeTradingCancelOpen      ScheduledTaskType = 10
	ScheduledTaskTypeXueqiuDocuments        ScheduledTaskType = 11
	ScheduledTaskTypeTHSDocuments           ScheduledTaskType = 12
	ScheduledTaskTypeEastmoneyDocuments     ScheduledTaskType = 13
	ScheduledTaskTypeConsensusNotification  ScheduledTaskType = 14
	ScheduledTaskTypeTopBloggerNotification ScheduledTaskType = 15
	// ScheduledTaskTypeTargetSupplement supplements the documents of target
	// names the operator mapped on the target governance page (manual only).
	ScheduledTaskTypeTargetSupplement ScheduledTaskType = 16
	// ScheduledTaskTypeHKDailySync stores the HK sessions since the last sync
	// for every recommended HK stock, plus the HK benchmark.
	ScheduledTaskTypeHKDailySync ScheduledTaskType = 17
	// ScheduledTaskTypeBloggerPoolDiscovery asks the desks for new candidate
	// accounts and queues them for admission (weekly).
	ScheduledTaskTypeBloggerPoolDiscovery ScheduledTaskType = 18
	// ScheduledTaskTypeBloggerPoolAdmission samples candidates' recent posts
	// and admits them to a trial or rejects them (daily).
	ScheduledTaskTypeBloggerPoolAdmission ScheduledTaskType = 19
	// ScheduledTaskTypeBloggerPoolTrial evaluates trial accounts and promotes
	// or drops those whose trial ended (daily).
	ScheduledTaskTypeBloggerPoolTrial ScheduledTaskType = 20
	// ScheduledTaskTypeBloggerPoolReview reviews every active account and
	// raises removal proposals for an operator (weekly).
	ScheduledTaskTypeBloggerPoolReview ScheduledTaskType = 21
	// ScheduledTaskTypeBloggerPoolPolling ranks the pool's accounts by how
	// often their posts carry recommendations and sends the desks their poll
	// priorities (daily).
	ScheduledTaskTypeBloggerPoolPolling ScheduledTaskType = 22
)

func (t ScheduledTaskType) Valid() bool {
	switch t {
	case ScheduledTaskTypeStockDailyPreviousDay, ScheduledTaskTypeEvaluationRecent, ScheduledTaskTypeOpenListDocuments, ScheduledTaskTypeSecurityMasterRefresh,
		ScheduledTaskTypeTradingPreopenDecision, ScheduledTaskTypeTradingExitMonitor, ScheduledTaskTypeTradingReconciliation, ScheduledTaskTypeTradingEODSnapshot:
		return true
	case ScheduledTaskTypeTradingPreflight, ScheduledTaskTypeTradingCancelOpen, ScheduledTaskTypeXueqiuDocuments, ScheduledTaskTypeTHSDocuments, ScheduledTaskTypeEastmoneyDocuments:
		return true
	case ScheduledTaskTypeConsensusNotification, ScheduledTaskTypeTopBloggerNotification, ScheduledTaskTypeTargetSupplement, ScheduledTaskTypeHKDailySync:
		return true
	case ScheduledTaskTypeBloggerPoolDiscovery, ScheduledTaskTypeBloggerPoolAdmission, ScheduledTaskTypeBloggerPoolTrial, ScheduledTaskTypeBloggerPoolReview,
		ScheduledTaskTypeBloggerPoolPolling:
		return true
	default:
		return false
	}
}

func (t ScheduledTaskType) String() string {
	switch t {
	case ScheduledTaskTypeStockDailyPreviousDay:
		return "STOCK_DAILY_PREVIOUS_DAY"
	case ScheduledTaskTypeEvaluationRecent:
		return "EVALUATION_RECENT"
	case ScheduledTaskTypeOpenListDocuments:
		return "OPENLIST_DOCUMENTS"
	case ScheduledTaskTypeSecurityMasterRefresh:
		return "SECURITY_MASTER_REFRESH"
	case ScheduledTaskTypeTradingPreopenDecision:
		return "TRADING_PREOPEN_DECISION"
	case ScheduledTaskTypeTradingExitMonitor:
		return "TRADING_EXIT_MONITOR"
	case ScheduledTaskTypeTradingReconciliation:
		return "TRADING_RECONCILIATION"
	case ScheduledTaskTypeTradingEODSnapshot:
		return "TRADING_EOD_SNAPSHOT"
	case ScheduledTaskTypeTradingPreflight:
		return "TRADING_PREFLIGHT"
	case ScheduledTaskTypeTradingCancelOpen:
		return "TRADING_CANCEL_OPEN"
	case ScheduledTaskTypeXueqiuDocuments:
		return "XUEQIU_DOCUMENTS"
	case ScheduledTaskTypeTHSDocuments:
		return "THS_DOCUMENTS"
	case ScheduledTaskTypeEastmoneyDocuments:
		return "EASTMONEY_DOCUMENTS"
	case ScheduledTaskTypeConsensusNotification:
		return "CONSENSUS_NOTIFICATION"
	case ScheduledTaskTypeTopBloggerNotification:
		return "TOP_BLOGGER_NOTIFICATION"
	case ScheduledTaskTypeTargetSupplement:
		return "TARGET_SUPPLEMENT"
	case ScheduledTaskTypeHKDailySync:
		return "HK_DAILY_SYNC"
	case ScheduledTaskTypeBloggerPoolDiscovery:
		return "BLOGGER_POOL_DISCOVERY"
	case ScheduledTaskTypeBloggerPoolAdmission:
		return "BLOGGER_POOL_ADMISSION"
	case ScheduledTaskTypeBloggerPoolTrial:
		return "BLOGGER_POOL_TRIAL"
	case ScheduledTaskTypeBloggerPoolReview:
		return "BLOGGER_POOL_REVIEW"
	case ScheduledTaskTypeBloggerPoolPolling:
		return "BLOGGER_POOL_POLLING"
	default:
		return "UNKNOWN_" + strconv.FormatUint(uint64(t), 10)
	}
}
