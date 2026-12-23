package balance

const (
	// LowAt is the number of sessions left that starts the talk about more.
	LowAt = 2
	// UntilDays is how long before the valid-until date the notice comes.
	UntilDays = 7

	NoticeLow   = "balance_low"
	NoticeUntil = "balance_until"
)

// TurnsLow is true when one change crosses from above LowAt to it or below.
func TurnsLow(before, after int) bool {
	return before > LowAt && after <= LowAt
}
