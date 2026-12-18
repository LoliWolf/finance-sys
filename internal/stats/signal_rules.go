package stats

import (
	"context"
	"fmt"
	"strings"
	"time"

	"finance-sys/internal/domain"
)

// SignalRule is a candidate rule over signals: a signal passes only when
// every set condition holds on what was known as it went out. The zero rule
// passes everything.
type SignalRule struct {
	// MaxPreReturn5D keeps signals whose last 5 sessions before the entry
	// rose less than this.
	MaxPreReturn5D *float64 `json:"max_pre_return_5d,omitempty"`
	// MaxVolumeRatio keeps signals whose last session before the entry
	// traded below this multiple of the 20 sessions before it.
	MaxVolumeRatio *float64 `json:"max_volume_ratio,omitempty"`
	// MaxBloggers keeps symbols that at most this many bloggers recommended
	// over the consensus look-back; 0 sets no cap.
	MaxBloggers int `json:"max_bloggers,omitempty"`
	// FirstMentionOnly keeps symbols nobody had recommended in the
	// first-mention span before the look-back.
	FirstMentionOnly bool `json:"first_mention_only,omitempty"`
	// Sources keeps symbols recommended through one of these sources (the
	// performance source keys); empty keeps all.
	Sources []string `json:"sources,omitempty"`
	// Participation keeps symbols with a recommendation of one of these
	// participation types (BUY, HOLD, RECOMMEND, WATCH, REPORT) over the
	// consensus look-back; empty keeps all. Recommendations analysed before
	// the label existed are unlabelled and never pass.
	Participation []string `json:"participation,omitempty"`
}

func (r SignalRule) Active() bool {
	return r.MaxPreReturn5D != nil || r.MaxVolumeRatio != nil || r.MaxBloggers > 0 || r.FirstMentionOnly || len(r.Sources) > 0 || len(r.Participation) > 0
}

// Validate rejects bounds no signal could meet, unknown sources and unknown
// participation types.
func (r SignalRule) Validate() error {
	switch {
	case r.MaxPreReturn5D != nil && (*r.MaxPreReturn5D <= -1 || *r.MaxPreReturn5D > 10):
		return fmt.Errorf("%w: max_pre_return_5d must be in (-1, 10]", ErrInvalidFilter)
	case r.MaxVolumeRatio != nil && (*r.MaxVolumeRatio <= 0 || *r.MaxVolumeRatio > 100):
		return fmt.Errorf("%w: max_volume_ratio must be in (0, 100]", ErrInvalidFilter)
	case r.MaxBloggers < 0:
		return fmt.Errorf("%w: max_bloggers must not be negative", ErrInvalidFilter)
	}
	for _, key := range r.Sources {
		if _, ok := metricSourceByKey(key); !ok {
			return fmt.Errorf("%w: unknown source %q", ErrInvalidFilter, key)
		}
	}
	for _, value := range r.Participation {
		if !domain.ParticipationType(value).Labelled() {
			return fmt.Errorf("%w: unknown participation type %q", ErrInvalidFilter, value)
		}
	}
	return nil
}

// accept judges one signal; a condition its data cannot settle fails it.
func (r SignalRule) accept(price signalPriceFeatures, bloggers int, firstMention bool, sources map[string]struct{}, participations map[string]struct{}) bool {
	if r.MaxPreReturn5D != nil && (price.PreReturn5 == nil || *price.PreReturn5 >= *r.MaxPreReturn5D) {
		return false
	}
	if r.MaxVolumeRatio != nil && (price.VolumeRatio == nil || *price.VolumeRatio >= *r.MaxVolumeRatio) {
		return false
	}
	if r.MaxBloggers > 0 && bloggers > r.MaxBloggers {
		return false
	}
	if r.FirstMentionOnly && !firstMention {
		return false
	}
	return anyKey(r.Sources, sources) && anyKey(r.Participation, participations)
}

// anyKey passes when no key is asked for or the set holds one of them.
func anyKey(keys []string, set map[string]struct{}) bool {
	if len(keys) == 0 {
		return true
	}
	for _, key := range keys {
		if _, ok := set[key]; ok {
			return true
		}
	}
	return false
}

// FilterSignalPositions keeps the positions the rule passes. Each is judged
// by the history's events that existed when it went out, over the look-back
// ending on its day, and by the bars dated before the session it is bought
// in. The history must reach back the look-back plus the first-mention span
// before the first position.
func (s *Service) FilterSignalPositions(ctx context.Context, history *SignalHistory, positions []SignalPosition, rule SignalRule, lookbackDays int, firstMentionDays int) ([]SignalPosition, error) {
	if !rule.Active() || len(positions) == 0 {
		return positions, nil
	}
	if err := rule.Validate(); err != nil {
		return nil, err
	}
	if lookbackDays < 1 || firstMentionDays < 1 {
		return nil, fmt.Errorf("signal rules need a positive look-back and first-mention span")
	}
	codes := make([]string, 0)
	seen := map[string]struct{}{}
	var first, last time.Time
	for _, position := range positions {
		code := strings.ToUpper(position.TSCode)
		if _, ok := seen[code]; !ok {
			seen[code] = struct{}{}
			codes = append(codes, code)
		}
		entry := signalEntryDay(position.SentAt)
		if first.IsZero() || entry.Before(first) {
			first = entry
		}
		if entry.After(last) {
			last = entry
		}
	}
	tape, err := s.loadSignalTape(ctx, codes, first.AddDate(0, 0, -signalTapeLeadDays), last.AddDate(0, 0, -1))
	if err != nil {
		return nil, err
	}
	byCode := map[string][]historyEvent{}
	for _, event := range history.events {
		code := strings.ToUpper(event.TSCode)
		if _, ok := seen[code]; ok {
			byCode[code] = append(byCode[code], event)
		}
	}
	kept := make([]SignalPosition, 0, len(positions))
	for _, position := range positions {
		code := strings.ToUpper(position.TSCode)
		asOf := history.AsOf(position.SentAt)
		day := dateOnlyUTC(position.Day)
		windowFrom := day.AddDate(0, 0, -(lookbackDays - 1))
		mentions := make([]signalMention, 0, len(byCode[code]))
		sources := map[string]struct{}{}
		participations := map[string]struct{}{}
		for _, event := range byCode[code] {
			if !asOf.counted(event.AvailableAt, event.SourceDocumentID) {
				continue
			}
			date := dateOnlyUTC(event.RecommendDate)
			mentions = append(mentions, signalMention{TSCode: code, BloggerID: event.BloggerID, RecommendDate: date})
			if !date.Before(windowFrom) && !date.After(day) {
				sources[signalSourceKey(event.SourceType)] = struct{}{}
				participations[event.ParticipationType] = struct{}{}
			}
		}
		bloggers, firstMention := mentionFeatures(mentions, day, lookbackDays, firstMentionDays)
		if rule.accept(tape.before(code, signalEntryDay(position.SentAt)), bloggers, firstMention, sources, participations) {
			kept = append(kept, position)
		}
	}
	return kept, nil
}

// signalEntryDay is the first day whose opening auction comes after sentAt
// (given in Asia/Shanghai): bars dated before it are what the buyer saw.
func signalEntryDay(sentAt time.Time) time.Time {
	day := time.Date(sentAt.Year(), sentAt.Month(), sentAt.Day(), 0, 0, 0, 0, time.UTC)
	if sentAt.Hour()*60+sentAt.Minute() >= marketOpenMinute {
		day = day.AddDate(0, 0, 1)
	}
	return day
}
