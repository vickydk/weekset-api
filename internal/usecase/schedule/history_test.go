package scheduleuc

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vickydk/weekset-api/internal/domain/user"
)

func TestHistoryGoesBackToTheFirstSession(t *testing.T) {
	svc, store := jakartaWeek(t)
	last := jakarta(2026, time.November, 30, 7, 0)
	for i := 0; i < 5; i++ {
		finished(t, store, fmt.Sprintf("s%d", i), "maya", "alex", last.AddDate(0, 0, -15*i))
	}
	finished(t, store, "other", "sam", "alex", last.Add(-time.Hour))

	first, err := svc.History(context.Background(), "maya", "", last.Add(time.Hour), 3, inCenter)
	require.NoError(t, err)
	require.Len(t, first.Bookings, 3)
	assert.Equal(t, "s0", first.Bookings[0].ID)
	require.False(t, first.NextBefore.IsZero())

	rest, err := svc.History(context.Background(), "maya", "", first.NextBefore, 3, inCenter)
	require.NoError(t, err)
	require.Len(t, rest.Bookings, 2)
	assert.Equal(t, "s3", rest.Bookings[0].ID)
	assert.Equal(t, "s4", rest.Bookings[1].ID)
	assert.True(t, rest.NextBefore.IsZero())
}

func TestHistoryIsForTheClientAndTheirTrainer(t *testing.T) {
	svc, store := jakartaWeek(t)
	at := jakarta(2026, time.November, 23, 7, 0)
	finished(t, store, "s0", "maya", "alex", at)
	after := at.Add(time.Hour)

	page, err := svc.History(context.Background(), "alex", "maya", after, 0, inCenter)
	require.NoError(t, err)
	require.Len(t, page.Bookings, 1)

	for _, call := range []struct{ caller, client string }{
		{"sam", "maya"}, {"kim", "maya"}, {"alex", ""}, {"lee", "maya"},
	} {
		headers := inCenter
		headers.BranchID = "branch"
		_, err := svc.History(context.Background(), call.caller, call.client, after, 0, headers)
		assert.ErrorIs(t, err, user.ErrNotFound, "%s reading %q", call.caller, call.client)
	}
}

func TestSkipAndMoveUseTheDateAtTheCenter(t *testing.T) {
	svc, store := jakartaWeek(t)
	ctx := context.Background()
	// 06:00 on Monday in Jakarta is 23:00 on Sunday in UTC.
	start := jakarta(2026, time.November, 23, 6, 0)
	week, err := svc.Repeat(ctx, "maya", start, start.Add(time.Hour), inCenter)
	require.NoError(t, err)
	seriesID := week.ID

	assert.ErrorIs(t, svc.Skip(ctx, "maya", seriesID, "2026-11-22", inCenter), user.ErrNotFound)
	require.NoError(t, svc.Skip(ctx, "maya", seriesID, "2026-11-23", inCenter))
	moved := jakarta(2026, time.November, 30, 7, 0)
	require.NoError(t, svc.Move(ctx, "maya", seriesID, "2026-11-30", moved, moved.Add(time.Hour), inCenter))

	rows, err := store.SeriesBookings(ctx, "center", seriesID)
	require.NoError(t, err)
	assert.Equal(t, "cancelled", rows[0].Status)
	assert.True(t, rows[1].StartsAt.Equal(moved))
	for _, row := range rows[2:] {
		assert.Equal(t, "requested", row.Status)
		assert.Equal(t, "06:00", row.StartsAt.In(moved.Location()).Format("15:04"))
	}
}
