package schedule

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestTheLocalDayStartsAtMidnightInTheCenter(t *testing.T) {
	jakarta := Zone("Asia/Jakarta")
	// 06:30 on Tuesday in Jakarta is still Monday in UTC.
	at := time.Date(2026, 11, 23, 23, 30, 0, 0, time.UTC)

	assert.Equal(t, "2026-11-24", LocalDay(at, jakarta))
	from, to := DayBounds(at, jakarta)
	assert.Equal(t, time.Date(2026, 11, 23, 17, 0, 0, 0, time.UTC), from.UTC())
	assert.Equal(t, time.Date(2026, 11, 24, 17, 0, 0, 0, time.UTC), to.UTC())
}

func TestAnUnknownZoneIsUTC(t *testing.T) {
	assert.Equal(t, time.UTC, Zone("Nowhere/Atlantis"))
}
