// Package reading_projector folds reading and queue events from the
// append-only event log into reading_sources and reading_queue_items.
package reading_projector

const (
	// LegacyReadRuleVersion marks reading_sources rows projected from historical
	// HomeItemOpened events rather than reading.session_ended.v1.
	LegacyReadRuleVersion = 0

	// ReadRuleVersionV2 identifies the session-based rule that scales the dwell with the body length even when the end was reached.
	ReadRuleVersionV2 = 2

	// ReadRuleV2MinReachedEndDwellMs is the floor dwell duration when the reader scrolled to the end of the article body.
	ReadRuleV2MinReachedEndDwellMs = int64(5000)

	// ReadRuleV2ReachedEndDivisor is how many times less dwell per character a session needs when it reached the end.
	ReadRuleV2ReachedEndDivisor = int64(4)

	// ReadRuleV2MinDwellMs is the floor dwell duration when body-length scaling
	// determines whether an article counted as read without reaching the end.
	ReadRuleV2MinDwellMs = int64(30000)

	// ReadRuleV2MsPerChar scales required foreground dwell with article body
	// length when body_length_chars > 0.
	ReadRuleV2MsPerChar = int64(30)
)

// EvaluateReadRuleV2 must stay equal to the rule in alt-backend's domain package, which marks the article read.
func EvaluateReadRuleV2(reachedEnd bool, activeDwellMs int64, bodyLengthChars int32) bool {
	fullDwellMs := int64(bodyLengthChars) * ReadRuleV2MsPerChar
	if reachedEnd && activeDwellMs >= max(ReadRuleV2MinReachedEndDwellMs, fullDwellMs/ReadRuleV2ReachedEndDivisor) {
		return true
	}
	return bodyLengthChars > 0 && activeDwellMs >= max(ReadRuleV2MinDwellMs, fullDwellMs)
}
