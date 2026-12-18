package domain

// BloggerPoolStatus is where one desk account stands in the blogger pool.
// The desks keep subscriptions and blacklists; the pool keeps FinanceSys's
// judgement of each account.
type BloggerPoolStatus string

const (
	// BloggerPoolStatusCandidate is found (discovery or the pool page) and
	// waits for its admission sample.
	BloggerPoolStatusCandidate BloggerPoolStatus = "CANDIDATE"
	// BloggerPoolStatusVerifying is subscribed for the admission sample: its
	// first posts are ACKed on the desk and analysed without being stored.
	BloggerPoolStatusVerifying BloggerPoolStatus = "VERIFYING"
	// BloggerPoolStatusTrial is admitted: its posts are analysed and stored
	// like any other, but stay out of the digests until promoted.
	BloggerPoolStatusTrial  BloggerPoolStatus = "TRIAL"
	BloggerPoolStatusActive BloggerPoolStatus = "ACTIVE"
	// BloggerPoolStatusRejected failed admission and is not checked again
	// before its reject_until.
	BloggerPoolStatusRejected BloggerPoolStatus = "REJECTED"
	// BloggerPoolStatusDropped failed its trial and was unsubscribed (the
	// desk subscription is paused, so it can be restored).
	BloggerPoolStatusDropped BloggerPoolStatus = "DROPPED"
	// BloggerPoolStatusUnsubscribed left the pool by an operator decision or
	// on the desk.
	BloggerPoolStatusUnsubscribed BloggerPoolStatus = "UNSUBSCRIBED"
	BloggerPoolStatusBlacklisted  BloggerPoolStatus = "BLACKLISTED"
)

// Subscribed reports whether the status expects an enabled desk subscription.
func (s BloggerPoolStatus) Subscribed() bool {
	return s == BloggerPoolStatusVerifying || s == BloggerPoolStatusTrial || s == BloggerPoolStatusActive
}

func (s BloggerPoolStatus) Valid() bool {
	switch s {
	case BloggerPoolStatusCandidate, BloggerPoolStatusVerifying, BloggerPoolStatusTrial, BloggerPoolStatusActive,
		BloggerPoolStatusRejected, BloggerPoolStatusDropped, BloggerPoolStatusUnsubscribed, BloggerPoolStatusBlacklisted:
		return true
	default:
		return false
	}
}

// Blogger pool origins: how an account entered the pool.
const (
	// BloggerPoolOriginLegacy was subscribed before the pool existed and
	// joined as ACTIVE.
	BloggerPoolOriginLegacy = "LEGACY"
	// BloggerPoolOriginDiscovery came from a desk discovery run.
	BloggerPoolOriginDiscovery = "DISCOVERY"
	// BloggerPoolOriginManual was added by hand: as a candidate on the pool
	// page, or subscribed directly on a desk (that one skips admission and
	// starts its trial).
	BloggerPoolOriginManual = "MANUAL"
)

// Blogger pool proposal actions, raised by the weekly review for an
// operator to confirm. NOTE only tags the account.
const (
	BloggerPoolProposalUnsubscribe = "UNSUBSCRIBE"
	BloggerPoolProposalBlacklist   = "BLACKLIST"
)

// Blogger pool rules: why an account was admitted, rejected, promoted,
// dropped, proposed or tagged.
const (
	BloggerPoolRuleLegacyImport = "LEGACY_IMPORT"
	BloggerPoolRuleManualAdd    = "MANUAL_ADD"
	BloggerPoolRuleDiscovered   = "DISCOVERED"
	BloggerPoolRuleBlacklisted  = "BLACKLISTED"

	BloggerPoolRuleLowFollowers     = "LOW_FOLLOWERS"
	BloggerPoolRuleNoRecentArticles = "NO_RECENT_ARTICLES"
	BloggerPoolRuleNoRecommendation = "NO_RECOMMENDATION"
	BloggerPoolRuleAdmitted         = "ADMITTED"
	BloggerPoolRuleNoBaseline       = "NO_BASELINE"
	BloggerPoolRuleSubscribeFailed  = "SUBSCRIBE_FAILED"

	BloggerPoolRuleTrialPassed       = "TRIAL_PASSED"
	BloggerPoolRuleTrialNoArticles   = "TRIAL_NO_ARTICLES"
	BloggerPoolRuleTrialNoRecommend  = "TRIAL_NO_RECOMMENDATION"
	BloggerPoolRuleTrialReportHeavy  = "TRIAL_REPORT_HEAVY"
	BloggerPoolRuleTrialPoorWinRate  = "TRIAL_POOR_WIN_RATE"
	BloggerPoolRuleInactive          = "INACTIVE"
	BloggerPoolRuleNeverRecommended  = "NEVER_RECOMMENDED"
	BloggerPoolRulePoorWinRate       = "POOR_WIN_RATE"
	BloggerPoolRuleReportHeavy       = "REPORT_HEAVY"
	BloggerPoolRuleDeskDisabled      = "DESK_DISABLED"
	BloggerPoolRuleDeskRemoved       = "DESK_REMOVED"
	BloggerPoolRuleDeskEnabled       = "DESK_ENABLED"
	BloggerPoolRuleDeskSubscribed    = "DESK_SUBSCRIBED"
	BloggerPoolRuleOperator          = "OPERATOR"
	BloggerPoolRuleOperatorUndo      = "OPERATOR_UNDO"
	BloggerPoolRuleOperatorDismissed = "OPERATOR_DISMISSED"
)

// Blogger pool decision actions recorded in blogger_pool_decisions.
const (
	BloggerPoolActionImport       = "IMPORT"
	BloggerPoolActionAddCandidate = "ADD_CANDIDATE"
	BloggerPoolActionVerify       = "VERIFY"
	// BloggerPoolActionRetry notes a verification step to try again; unlike
	// VERIFY it does not count against the admission budget.
	BloggerPoolActionRetry       = "RETRY"
	BloggerPoolActionAdmit       = "ADMIT"
	BloggerPoolActionReject      = "REJECT"
	BloggerPoolActionPromote     = "PROMOTE"
	BloggerPoolActionDrop        = "DROP"
	BloggerPoolActionPropose     = "PROPOSE"
	BloggerPoolActionNote        = "NOTE"
	BloggerPoolActionUnsubscribe = "UNSUBSCRIBE"
	BloggerPoolActionBlacklist   = "BLACKLIST"
	BloggerPoolActionDismiss     = "DISMISS"
	BloggerPoolActionRestore     = "RESTORE"
	BloggerPoolActionDeskSync    = "DESK_SYNC"
)

// Blogger pool evaluation kinds.
const (
	BloggerPoolEvaluationTrial  = "TRIAL"
	BloggerPoolEvaluationReview = "REVIEW"
)
