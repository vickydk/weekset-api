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
)

var (
	oldHour = jakarta(2026, time.November, 23, 7, 0)
	newHour = jakarta(2026, time.November, 24, 6, 0)
)

// waitingMove is Maya's confirmed session with a request for another hour.
func waitingMove(t *testing.T) (*Service, *memory.Store) {
	t.Helper()
	svc, store := jakartaWeek(t)
	booked(t, store, "one", oldHour)
	_, err := svc.MoveOne(context.Background(), "maya", "one", newHour, newHour.Add(time.Hour), inCenter)
	require.NoError(t, err)
	return svc, store
}

func TestAWaitingMoveHoldsBothHours(t *testing.T) {
	ctx := context.Background()
	svc, _ := waitingMove(t)
	for _, hour := range []time.Time{oldHour, newHour} {
		_, err := svc.Request(ctx, "sam", hour, hour.Add(time.Hour), inCenter)
		assert.ErrorIs(t, err, schedule.ErrHourBooked)
	}
	hours, err := svc.Hours(ctx, "sam", newHour, newHour.Add(2*time.Hour), "", inCenter)
	require.NoError(t, err)
	require.Len(t, hours.Windows, 1)
	assert.False(t, hours.Windows[0].Start.Equal(newHour))

	later := jakarta(2026, time.November, 25, 6, 0)
	_, err = svc.MoveOne(ctx, "maya", "one", later, later.Add(time.Hour), inCenter)
	assert.ErrorIs(t, err, schedule.ErrMoveWaiting)
}

func TestEveryNoFreesTheNewHour(t *testing.T) {
	ctx := context.Background()
	for name, end := range map[string]func(svc *Service) error{
		"declined": func(svc *Service) error { _, err := svc.DeclineMove(ctx, "alex", "one", inCenter); return err },
		"dropped":  func(svc *Service) error { _, err := svc.DropMove(ctx, "maya", "one", inCenter); return err },
		"cancelled": func(svc *Service) error {
			_, err := svc.Decide(ctx, "maya", "one", "cancelled", inCenter)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			svc, store := waitingMove(t)
			require.NoError(t, end(svc))
			found, err := store.FindBooking(ctx, "center", "one")
			require.NoError(t, err)
			assert.Nil(t, found.Move)
			assert.True(t, found.StartsAt.Equal(oldHour))
			_, err = svc.Request(ctx, "sam", newHour, newHour.Add(time.Hour), inCenter)
			assert.NoError(t, err)
			_, err = svc.ConfirmMove(ctx, "alex", "one", inCenter)
			assert.ErrorIs(t, err, schedule.ErrMoveClosed)
		})
	}
}

func TestAMoveEndsAtTheStartAndTheOldSessionStays(t *testing.T) {
	ctx := context.Background()
	svc, store := waitingMove(t)
	open(t, svc, 6)
	at(svc, oldHour)
	_, err := svc.ConfirmMove(ctx, "alex", "one", inCenter)
	assert.ErrorIs(t, err, schedule.ErrMoveClosed, "exactly at the deadline is too late")
	_, err = svc.Request(ctx, "sam", newHour, newHour.Add(time.Hour), inCenter)
	assert.NoError(t, err)

	at(svc, oldHour.Add(time.Minute))
	_, err = svc.NoShow(ctx, "alex", "one", inCenter)
	require.NoError(t, err)
	assert.Equal(t, "no_show", statusOf(t, store, "one"))
	assert.Equal(t, 5, left(t, svc))
}

func TestAnEarlierNewHourIsTheDeadline(t *testing.T) {
	ctx := context.Background()
	svc, store := jakartaWeek(t)
	booked(t, store, "one", oldHour)
	sooner := jakarta(2026, time.November, 21, 6, 0)
	asked, err := svc.MoveOne(ctx, "maya", "one", sooner, sooner.Add(time.Hour), inCenter)
	require.NoError(t, err)
	assert.True(t, asked.Move.ExpiresAt.Equal(sooner))
}

func TestAskingInTimeKeepsACancelFreeUntilTheAnswer(t *testing.T) {
	ctx := context.Background()
	svc, store := waitingMove(t)
	open(t, svc, 6)
	at(svc, oldHour.Add(-time.Hour))
	preview, err := svc.PreviewCancel(ctx, "maya", "one", inCenter)
	require.NoError(t, err)
	assert.False(t, preview.Late)
	assert.False(t, preview.Counts)

	_, err = svc.DeclineMove(ctx, "alex", "one", inCenter)
	require.NoError(t, err)
	preview, err = svc.PreviewCancel(ctx, "maya", "one", inCenter)
	require.NoError(t, err)
	assert.True(t, preview.Counts, "after a no the normal rule applies")

	svc, store = waitingMove(t)
	open(t, svc, 6)
	at(svc, oldHour.Add(-time.Hour))
	_, err = svc.Decide(ctx, "maya", "one", "cancelled", inCenter)
	require.NoError(t, err)
	assert.Equal(t, "cancelled", statusOf(t, store, "one"))
	assert.Equal(t, 6, left(t, svc))
}

func TestALateRequestIsTheTrainersChoice(t *testing.T) {
	ctx := context.Background()
	late := func() (*Service, *memory.Store) {
		svc, store := jakartaWeek(t)
		booked(t, store, "one", oldHour)
		open(t, svc, 6)
		at(svc, oldHour.Add(-10*time.Hour))
		asked, err := svc.MoveOne(ctx, "maya", "one", newHour, newHour.Add(time.Hour), inCenter)
		require.NoError(t, err)
		assert.False(t, asked.AskedInTime())
		return svc, store
	}

	svc, _ := late()
	moved, err := svc.ConfirmMove(ctx, "alex", "one", inCenter)
	require.NoError(t, err)
	assert.True(t, moved.StartsAt.Equal(newHour))
	assert.Equal(t, 6, left(t, svc), "a yes uses no session")
	preview, err := svc.PreviewCancel(ctx, "maya", "one", inCenter)
	require.NoError(t, err)
	assert.False(t, preview.Late, "the cut-off follows the new hour")

	svc, store := late()
	_, err = svc.Decide(ctx, "maya", "one", "cancelled", inCenter)
	require.NoError(t, err)
	assert.Equal(t, "late_cancelled", statusOf(t, store, "one"), "asking late does not make a cancel free")
	assert.Equal(t, 5, left(t, svc))
}

func TestOnlyTheTwoPeopleAnswerAMove(t *testing.T) {
	ctx := context.Background()
	svc, _ := waitingMove(t)
	for _, caller := range []string{"maya", "kim", "sam", "lee"} {
		_, err := svc.ConfirmMove(ctx, caller, "one", inCenter)
		assert.ErrorIs(t, err, user.ErrNotFound, caller)
	}
	_, err := svc.DropMove(ctx, "alex", "one", inCenter)
	assert.ErrorIs(t, err, user.ErrNotFound)
}

func TestARequestMovesAtOnceAndStillWaits(t *testing.T) {
	ctx := context.Background()
	svc, store := jakartaWeek(t)
	asked, err := svc.Request(ctx, "maya", oldHour, oldHour.Add(time.Hour), inCenter)
	require.NoError(t, err)
	moved, err := svc.MoveOne(ctx, "maya", asked.ID, newHour, newHour.Add(time.Hour), inCenter)
	require.NoError(t, err)
	assert.Equal(t, "requested", moved.Status)
	assert.True(t, moved.StartsAt.Equal(newHour))
	assert.Nil(t, moved.Move)
	assert.Equal(t, 1, notices(t, store, "alex", "moved"))
}

func TestAFixedWeekSavesTheFreeDatesAndListsTheRest(t *testing.T) {
	ctx := context.Background()
	svc, store := waitingMove(t)
	// newHour is a Tuesday the move holds. The next Tuesday is closed.
	_, err := svc.CloseHour(ctx, "alex", newHour.AddDate(0, 0, 7), newHour.AddDate(0, 0, 7).Add(time.Hour), inCenter)
	require.NoError(t, err)
	week, err := svc.Repeat(ctx, "sam", newHour, newHour.Add(time.Hour), inCenter)
	require.NoError(t, err)
	assert.Len(t, week.Booked, schedule.SeriesWeeks-2)
	require.Len(t, week.Clashes, 2)
	assert.Equal(t, schedule.ClashBooked, week.Clashes[0].Reason)
	assert.Equal(t, schedule.ClashNotOpen, week.Clashes[1].Reason)
	rows, err := store.SeriesBookings(ctx, "center", week.ID)
	require.NoError(t, err)
	assert.Len(t, rows, schedule.SeriesWeeks-2)

	closed := jakarta(2026, time.November, 24, 12, 0)
	_, err = svc.Repeat(ctx, "sam", closed, closed.Add(time.Hour), inCenter)
	assert.ErrorIs(t, err, schedule.ErrNoFreeDates)
}

func TestTheCutoffIsTheOneOfTheBooking(t *testing.T) {
	ctx := context.Background()
	svc, store := jakartaWeek(t)
	booked(t, store, "one", oldHour)
	require.NoError(t, svc.SetPolicy(ctx, "alex", schedule.Policy{CutoffHours: 48, LateCancelCounts: true}, inCenter))
	booked(t, store, "two", newHour)
	at(svc, oldHour.Add(-12*time.Hour))
	first, err := svc.PreviewCancel(ctx, "maya", "one", inCenter)
	require.NoError(t, err)
	assert.False(t, first.Late, "exactly at the cut-off is in time")
	second, err := svc.PreviewCancel(ctx, "maya", "two", inCenter)
	require.NoError(t, err)
	assert.True(t, second.Late)
	assert.Equal(t, 48, second.Policy.CutoffHours)
}
