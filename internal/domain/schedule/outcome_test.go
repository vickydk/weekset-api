package schedule

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestCancelFollowsTheCutoff(t *testing.T) {
	start := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)
	lenient := Policy{CutoffHours: 12}
	for name, tc := range map[string]struct {
		policy    Policy
		status    Status
		byTrainer bool
		before    time.Duration
		want      Outcome
		err       error
	}{
		"client before the cut-off":       {DefaultPolicy, StatusConfirmed, false, 13 * time.Hour, Outcome{Status: StatusCancelled}, nil},
		"client exactly at the cut-off":   {DefaultPolicy, StatusConfirmed, false, 12 * time.Hour, Outcome{Status: StatusCancelled}, nil},
		"client one second late":          {DefaultPolicy, StatusConfirmed, false, 12*time.Hour - time.Second, Outcome{StatusLateCancelled, true}, nil},
		"late, and the rule is off":       {lenient, StatusConfirmed, false, time.Hour, Outcome{Status: StatusLateCancelled}, nil},
		"trainer one minute before":       {DefaultPolicy, StatusConfirmed, true, time.Minute, Outcome{Status: StatusCancelled}, nil},
		"trainer after the start":         {DefaultPolicy, StatusConfirmed, true, -time.Minute, Outcome{Status: StatusCancelled}, nil},
		"a request that was not answered": {DefaultPolicy, StatusRequested, false, time.Minute, Outcome{Status: StatusCancelled}, nil},
		"client after the start":          {DefaultPolicy, StatusConfirmed, false, 0, Outcome{}, ErrCannotCancel},
		"a finished session":              {DefaultPolicy, StatusCompleted, true, time.Hour, Outcome{}, ErrCannotCancel},
		"a no-show":                       {DefaultPolicy, StatusNoShow, true, time.Hour, Outcome{}, ErrCannotCancel},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := tc.policy.Cancel(tc.status, tc.byTrainer, start, start.Add(-tc.before))
			assert.ErrorIs(t, err, tc.err)
			assert.Equal(t, tc.want, got)
		})
	}
}

func TestNoShowNeedsAConfirmedSessionThatStarted(t *testing.T) {
	start := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)

	_, err := DefaultPolicy.NoShow(StatusConfirmed, start, start.Add(-time.Second))
	assert.ErrorIs(t, err, ErrNotStarted)
	_, err = DefaultPolicy.NoShow(StatusRequested, start, start)
	assert.ErrorIs(t, err, ErrNotConfirmed)
	got, err := DefaultPolicy.NoShow(StatusConfirmed, start, start)
	assert.NoError(t, err)
	assert.Equal(t, Outcome{StatusNoShow, true}, got)
	got, err = Policy{}.NoShow(StatusConfirmed, start, start)
	assert.NoError(t, err)
	assert.False(t, got.Counts)
}
