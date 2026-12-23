package scheduleuc

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vickydk/weekset-api/internal/adapter/memory"
	"github.com/vickydk/weekset-api/internal/domain/schedule"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

var oneSet = []port.SessionSet{{ExerciseName: "squat", Reps: 5, Load: "40", Unit: "kg"}}

// asked is one hour Maya requested, moved to a status.
func asked(t *testing.T, store *memory.Store, status schedule.Status) string {
	t.Helper()
	start := jakarta(2026, time.November, 24, 7, 0)
	booking := port.Booking{
		ID: "hour", FitnessCenterID: "center", BranchID: "branch", TrainerUserID: "alex", ClientUserID: "maya",
		StartsAt: start.UTC(), EndsAt: start.Add(time.Hour).UTC(), Status: string(status),
	}
	require.NoError(t, store.InsertBooking(context.Background(), booking))
	return booking.ID
}

func statusOf(t *testing.T, store *memory.Store, id string) string {
	t.Helper()
	booking, err := store.FindBooking(context.Background(), "center", id)
	require.NoError(t, err)
	return booking.Status
}

func kinds(t *testing.T, store *memory.Store, userID string) []string {
	t.Helper()
	rows, err := store.ListNotifications(context.Background(), "center", userID)
	require.NoError(t, err)
	out := []string{}
	for _, row := range rows {
		out = append(out, row.Kind)
	}
	return out
}

func TestOnlyAConfirmedSessionTakesAFirstLog(t *testing.T) {
	for status, want := range map[schedule.Status]error{
		schedule.StatusRequested: schedule.ErrNotConfirmed,
		schedule.StatusDeclined:  schedule.ErrNotConfirmed,
		schedule.StatusCancelled: schedule.ErrNotConfirmed,
		schedule.StatusCompleted: schedule.ErrNotConfirmed,
		schedule.StatusConfirmed: nil,
	} {
		t.Run(string(status), func(t *testing.T) {
			svc, store := jakartaWeek(t)
			id := asked(t, store, status)
			_, err := svc.WriteLog(context.Background(), "alex", id, "felt strong", oneSet, time.Time{}, inCenter)
			if want == nil {
				require.NoError(t, err)
				assert.Equal(t, "completed", statusOf(t, store, id))
				return
			}
			assert.ErrorIs(t, err, want)
			assert.Equal(t, string(status), statusOf(t, store, id))
			_, err = store.FindLog(context.Background(), "center", id)
			assert.ErrorIs(t, err, user.ErrNotFound)
		})
	}
}

func TestALogIsNotReplacedByAnOldOrBlindSave(t *testing.T) {
	svc, store := jakartaWeek(t)
	ctx := context.Background()
	id := asked(t, store, schedule.StatusConfirmed)
	first, err := svc.WriteLog(ctx, "alex", id, "first", oneSet, time.Time{}, inCenter)
	require.NoError(t, err)

	_, err = svc.WriteLog(ctx, "alex", id, "blind", nil, time.Time{}, inCenter)
	assert.ErrorIs(t, err, schedule.ErrLogExists)

	second, err := svc.WriteLog(ctx, "alex", id, "second", oneSet, first.UpdatedAt, inCenter)
	require.NoError(t, err)
	assert.Equal(t, first.ID, second.ID)

	_, err = svc.WriteLog(ctx, "alex", id, "late", oneSet, first.UpdatedAt.Add(-time.Second), inCenter)
	assert.ErrorIs(t, err, schedule.ErrLogChanged)
	saved, err := svc.ReadLog(ctx, "maya", id, inCenter)
	require.NoError(t, err)
	assert.Equal(t, "second", saved.Note)
}

func TestOnlyAnOpenSessionCanBeCancelled(t *testing.T) {
	for status, want := range map[schedule.Status]error{
		schedule.StatusRequested: nil,
		schedule.StatusConfirmed: nil,
		schedule.StatusDeclined:  schedule.ErrCannotCancel,
		schedule.StatusCancelled: schedule.ErrCannotCancel,
		schedule.StatusCompleted: schedule.ErrCannotCancel,
	} {
		t.Run(string(status), func(t *testing.T) {
			svc, store := jakartaWeek(t)
			id := asked(t, store, status)
			_, err := svc.Decide(context.Background(), "maya", id, "cancelled", inCenter)
			assert.ErrorIs(t, err, want)
			if want != nil {
				assert.Equal(t, string(status), statusOf(t, store, id))
				assert.Empty(t, kinds(t, store, "alex"))
			}
		})
	}
}

func TestTheOtherPersonIsTold(t *testing.T) {
	ctx := context.Background()
	svc, store := jakartaWeek(t)
	id := asked(t, store, schedule.StatusRequested)
	_, err := svc.Decide(ctx, "alex", id, "confirmed", inCenter)
	require.NoError(t, err)
	_, err = svc.Decide(ctx, "alex", id, "confirmed", inCenter)
	assert.ErrorIs(t, err, schedule.ErrNotWaiting)
	_, err = svc.Decide(ctx, "maya", id, "cancelled", inCenter)
	require.NoError(t, err)

	assert.Equal(t, []string{"confirmed"}, kinds(t, store, "maya"))
	assert.Equal(t, []string{"cancelled"}, kinds(t, store, "alex"))
}

func TestAFixedWeekIsOneDecision(t *testing.T) {
	ctx := context.Background()
	svc, store := jakartaWeek(t)
	start := jakarta(2026, time.November, 23, 6, 0)
	week, err := svc.Repeat(ctx, "maya", start, start.Add(time.Hour), inCenter)
	require.NoError(t, err)
	seriesID := week.ID
	assert.Equal(t, []string{"series_requested"}, kinds(t, store, "alex"))
	require.NoError(t, svc.Skip(ctx, "maya", seriesID, "2026-11-30", inCenter))

	for _, caller := range []string{"maya", "kim"} {
		_, err = svc.DecideSeries(ctx, caller, seriesID, "confirmed", inCenter)
		assert.ErrorIs(t, err, user.ErrNotFound)
	}
	changed, err := svc.DecideSeries(ctx, "alex", seriesID, "confirmed", inCenter)
	require.NoError(t, err)
	assert.Equal(t, schedule.SeriesWeeks-1, changed)
	assert.Equal(t, []string{"series_confirmed"}, kinds(t, store, "maya"))
	rows, err := store.SeriesBookings(ctx, "center", seriesID)
	require.NoError(t, err)
	assert.Equal(t, "cancelled", rows[1].Status)

	_, err = svc.DecideSeries(ctx, "alex", seriesID, "declined", inCenter)
	assert.ErrorIs(t, err, schedule.ErrNotWaiting)
}

func TestDecliningAFixedWeekFreesTheHours(t *testing.T) {
	ctx := context.Background()
	svc, _ := jakartaWeek(t)
	start := jakarta(2026, time.November, 23, 6, 0)
	week, err := svc.Repeat(ctx, "maya", start, start.Add(time.Hour), inCenter)
	require.NoError(t, err)
	seriesID := week.ID
	_, err = svc.Request(ctx, "sam", start, start.Add(time.Hour), inCenter)
	require.ErrorIs(t, err, schedule.ErrHourBooked)

	_, err = svc.DecideSeries(ctx, "alex", seriesID, "declined", inCenter)
	require.NoError(t, err)
	_, err = svc.Request(ctx, "sam", start, start.Add(time.Hour), inCenter)
	assert.NoError(t, err)
}

func TestAFinishedDateOfAFixedWeekStaysPut(t *testing.T) {
	ctx := context.Background()
	svc, store := jakartaWeek(t)
	start := jakarta(2026, time.November, 23, 6, 0)
	week, err := svc.Repeat(ctx, "maya", start, start.Add(time.Hour), inCenter)
	require.NoError(t, err)
	seriesID := week.ID
	_, err = svc.DecideSeries(ctx, "alex", seriesID, "confirmed", inCenter)
	require.NoError(t, err)
	rows, err := store.SeriesBookings(ctx, "center", seriesID)
	require.NoError(t, err)
	_, err = svc.WriteLog(ctx, "alex", rows[0].ID, "", oneSet, time.Time{}, inCenter)
	require.NoError(t, err)

	assert.ErrorIs(t, svc.Skip(ctx, "maya", seriesID, "2026-11-23", inCenter), schedule.ErrCannotCancel)
	later := start.Add(time.Hour)
	assert.ErrorIs(t, svc.Move(ctx, "maya", seriesID, "2026-11-23", later, later.Add(time.Hour), inCenter), schedule.ErrCannotMove)
	assert.Equal(t, "completed", statusOf(t, store, rows[0].ID))
}
