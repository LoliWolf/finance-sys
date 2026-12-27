package config

type DatabaseDriver string

const (
	DatabaseDriverMySQL DatabaseDriver = "mysql"
)

type LogLevel string

const (
	LogLevelDebug LogLevel = "DEBUG"
	LogLevelInfo  LogLevel = "INFO"
	LogLevelWarn  LogLevel = "WARN"
	LogLevelError LogLevel = "ERROR"
)

type LLMProvider string

const (
	LLMProviderOpenAICompatible LLMProvider = "openai_compatible"
)

// LLMReasoningEffort is passed through as the OpenAI-compatible
// reasoning_effort request field. Empty omits the field so the provider
// default applies; providers may support only a subset of the levels.
type LLMReasoningEffort string

const (
	LLMReasoningEffortProviderDefault LLMReasoningEffort = ""
	LLMReasoningEffortNone            LLMReasoningEffort = "none"
	LLMReasoningEffortMinimal         LLMReasoningEffort = "minimal"
	LLMReasoningEffortLow             LLMReasoningEffort = "low"
	LLMReasoningEffortMedium          LLMReasoningEffort = "medium"
	LLMReasoningEffortHigh            LLMReasoningEffort = "high"
	LLMReasoningEffortXHigh           LLMReasoningEffort = "xhigh"
)

func (effort LLMReasoningEffort) Valid() bool {
	switch effort {
	case LLMReasoningEffortProviderDefault, LLMReasoningEffortNone, LLMReasoningEffortMinimal,
		LLMReasoningEffortLow, LLMReasoningEffortMedium, LLMReasoningEffortHigh, LLMReasoningEffortXHigh:
		return true
	default:
		return false
	}
}

type AgentMode string

const (
	AgentModePrimary AgentMode = "primary"
	AgentModeShadow  AgentMode = "shadow"
)

type RuleStrategy string

const (
	RuleStrategyTextReferencePrice RuleStrategy = "TEXT_REFERENCE_PRICE"
)

// Entry price rules of the recommendation evaluation.
const (
	// EntryPriceRuleNextTradeOpen buys at the open of the first trading date
	// after the recommend date.
	EntryPriceRuleNextTradeOpen = "NEXT_TRADE_OPEN"
	// EntryPriceRuleFirstOpenAfterPublish buys at the first open after the
	// post went out: a post with a known publish time before that day's
	// opening auction closed buys that day's open. Posts without a known
	// publish time (OpenList compilations, manual uploads) keep
	// EntryPriceRuleNextTradeOpen.
	EntryPriceRuleFirstOpenAfterPublish = "FIRST_OPEN_AFTER_PUBLISH"
)
