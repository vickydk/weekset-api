package scheduleuc

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vickydk/weekset-api/internal/adapter/memory"
	"github.com/vickydk/weekset-api/internal/domain/balance"
	"github.com/vickydk/weekset-api/internal/domain/membership"
	"github.com/vickydk/weekset-api/internal/domain/schedule"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

// The hour asked() stores.
var sessionStart = jakarta(2026, time.November, 24, 7, 0)

func confirmed(t *testing.T, id, clientID string, start time.Time, store *memory.Store) {
	t.Helper()
	require.NoError(t, store.InsertBooking(context.Background(), port.Booking{
		ID: id, FitnessCenterID: "center", BranchID: "branch", TrainerUserID: "alex", ClientUserID: clientID,
		StartsAt: start.UTC(), EndsAt: start.Add(time.Hour).UTC(), Status: "confirmed",
	}))
}

func left(t *testing.T, svc *Service) int {
	t.Helper()
	own, err := svc.ClientBalance(context.Background(), "maya", "", inCenter)
	require.NoError(t, err)
	seen, err := svc.ClientBalance(context.Background(), "alex", "maya", inCenter)
	require.NoError(t, err)
	require.Equal(t, own, seen, "the client and the trainer see the same balance")
	return own.Left
}

func open(t *testing.T, svc *Service, sessions int) {
	t.Helper()
	_, err := svc.AddBalance(context.Background(), "alex", "maya", balance.ReasonOpening, sessions, "", inCenter)
	require.NoError(t, err)
}

func TestThePreviewMatchesTheCancel(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		before time.Duration
		status string
		counts bool
	}{
		"in time": {24 * time.Hour, "cancelled", false},
		"late":    {2 * time.Hour, "late_cancelled", true},
	} {
		t.Run(name, func(t *testing.T) {
			svc, store := jakartaWeek(t)
			id := asked(t, store, schedule.StatusConfirmed)
			open(t, svc, 6)
			at(svc, sessionStart.Add(-tc.before))

			preview, err := svc.PreviewCancel(ctx, "maya", id, inCenter)
			require.NoError(t, err)
			assert.Equal(t, tc.counts, preview.Counts)
			assert.Equal(t, tc.status == "late_cancelled", preview.Late)
			assert.Equal(t, "confirmed", statusOf(t, store, id), "a preview changes nothing")

			booking, err := svc.Decide(ctx, "maya", id, "cancelled", inCenter)
			require.NoError(t, err)
			assert.Equal(t, tc.status, booking.Status)
			assert.Equal(t, []string{tc.status}, kinds(t, store, "alex"))
			want := 6
			if tc.counts {
				want = 5
			}
			assert.Equal(t, want, left(t, svc))
		})
	}
}

func TestSkippingAFixedDateFollowsTheSameRule(t *testing.T) {
	ctx := context.Background()
	svc, store := jakartaWeek(t)
	start := jakarta(2026, time.November, 23, 6, 0)
	week, err := svc.Repeat(ctx, "maya", start, start.Add(time.Hour), inCenter)
	require.NoError(t, err)
	seriesID := week.ID
	_, err = svc.DecideSeries(ctx, "alex", seriesID, "confirmed", inCenter)
	require.NoError(t, err)
	at(svc, start.Add(-time.Hour))
	require.NoError(t, svc.Skip(ctx, "maya", seriesID, "2026-11-23", inCenter))
	require.NoError(t, svc.Skip(ctx, "maya", seriesID, "2026-11-30", inCenter))
	rows, err := store.SeriesBookings(ctx, "center", seriesID)
	require.NoError(t, err)
	assert.Equal(t, "late_cancelled", rows[0].Status)
	assert.Equal(t, "cancelled", rows[1].Status)
}

func TestANewPolicyIsForSessionsBookedAfterIt(t *testing.T) {
	ctx := context.Background()
	svc, store := jakartaWeek(t)
	open(t, svc, 6)
	id := asked(t, store, schedule.StatusConfirmed)
	confirmed(t, "next", "maya", sessionStart.Add(24*time.Hour), store)
	at(svc, sessionStart.Add(time.Minute))
	first, err := svc.NoShow(ctx, "alex", id, inCenter)
	require.NoError(t, err)
	assert.True(t, *first.Counts)

	require.NoError(t, svc.SetPolicy(ctx, "alex", schedule.Policy{CutoffHours: 24}, inCenter))
	seen, err := svc.Policy(ctx, "maya", inCenter)
	require.NoError(t, err)
	assert.Equal(t, 24, seen.CutoffHours)
	old, err := store.FindBooking(ctx, "center", id)
	require.NoError(t, err)
	assert.True(t, *old.Counts)

	confirmed(t, "after", "maya", sessionStart.Add(48*time.Hour), store)
	at(svc, sessionStart.Add(49*time.Hour))
	second, err := svc.NoShow(ctx, "alex", "next", inCenter)
	require.NoError(t, err)
	assert.True(t, *second.Counts, "booked under the old rule")
	third, err := svc.NoShow(ctx, "alex", "after", inCenter)
	require.NoError(t, err)
	assert.False(t, *third.Counts)
	assert.Equal(t, 4, left(t, svc))
}

func TestNoShowAndWaiveBelongToTheTrainer(t *testing.T) {
	ctx := context.Background()
	svc, store := jakartaWeek(t)
	open(t, svc, 6)
	id := asked(t, store, schedule.StatusConfirmed)

	at(svc, sessionStart.Add(-time.Second))
	_, err := svc.NoShow(ctx, "alex", id, inCenter)
	assert.ErrorIs(t, err, schedule.ErrNotStarted)
	at(svc, sessionStart)
	for _, caller := range []string{"maya", "kim", "sam"} {
		_, err := svc.NoShow(ctx, caller, id, inCenter)
		assert.ErrorIs(t, err, user.ErrNotFound)
	}
	_, err = svc.Waive(ctx, "alex", id, inCenter)
	assert.ErrorIs(t, err, schedule.ErrCannotWaive)

	_, err = svc.NoShow(ctx, "alex", id, inCenter)
	require.NoError(t, err)
	assert.Equal(t, 5, left(t, svc))
	_, err = svc.Waive(ctx, "maya", id, inCenter)
	assert.ErrorIs(t, err, user.ErrNotFound)
	waived, err := svc.Waive(ctx, "alex", id, inCenter)
	require.NoError(t, err)
	assert.Equal(t, "no_show", waived.Status)
	assert.False(t, *waived.Counts)
	assert.Equal(t, 6, left(t, svc))
	_, err = svc.Waive(ctx, "alex", id, inCenter)
	assert.ErrorIs(t, err, schedule.ErrCannotWaive)
	assert.Equal(t, []string{"no_show", "waived"}, kinds(t, store, "maya"))
}

func TestThePolicyIsChecked(t *testing.T) {
	ctx := context.Background()
	svc, _ := jakartaWeek(t)
	own, err := svc.Policy(ctx, "alex", inCenter)
	require.NoError(t, err)
	assert.Equal(t, schedule.DefaultPolicy, own)
	for _, hours := range []int{-1, 169} {
		var denied *membership.AccessError
		require.ErrorAs(t, svc.SetPolicy(ctx, "alex", schedule.Policy{CutoffHours: hours}, inCenter), &denied)
		assert.Equal(t, membership.CodeValidation, denied.Code)
	}
	assert.Error(t, svc.SetPolicy(ctx, "maya", schedule.DefaultPolicy, inCenter))
}

func TestABookingSaysWhenTheTrainerCancelledIt(t *testing.T) {
	ctx := context.Background()
	svc, store := jakartaWeek(t)
	booked(t, store, "by-alex", jakarta(2026, time.November, 23, 7, 0))
	booked(t, store, "by-maya", jakarta(2026, time.November, 24, 7, 0))
	_, err := svc.Decide(ctx, "alex", "by-alex", "cancelled", inCenter)
	require.NoError(t, err)
	_, err = svc.Decide(ctx, "maya", "by-maya", "cancelled", inCenter)
	require.NoError(t, err)
	first, err := store.FindBooking(ctx, "center", "by-alex")
	require.NoError(t, err)
	assert.True(t, first.ByTrainer)
	assert.False(t, *first.Counts)
	second, err := store.FindBooking(ctx, "center", "by-maya")
	require.NoError(t, err)
	assert.False(t, second.ByTrainer)
}
