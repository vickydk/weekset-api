//go:build integration

package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vickydk/weekset-api/internal/domain/schedule"
	"github.com/vickydk/weekset-api/internal/port"
)

func TestAWaitingMoveHoldsTheNewHourUntilItEnds(t *testing.T) {
	store := weekStore(t)
	ctx := context.Background()
	id, start := newTestID(), time.Now().UTC().Truncate(time.Hour).AddDate(0, 0, 3)
	next, until := start.AddDate(0, 0, 1), start.Add(-12*time.Hour)
	require.NoError(t, store.InsertBooking(ctx, hour(id, start, "confirmed")))
	require.NoError(t, store.SetComing(ctx, testCenter, id, start.Add(-20*time.Hour)))
	assert.ErrorIs(t, store.MoveBooking(ctx, testCenter, id, next, next.Add(time.Hour)), schedule.ErrStatusChanged)

	require.NoError(t, store.AskMove(ctx, testCenter, id, next, next.Add(time.Hour), until))
	assert.ErrorIs(t, store.AskMove(ctx, testCenter, id, next, next.Add(time.Hour), until), schedule.ErrMoveWaiting)
	assert.ErrorIs(t, store.InsertBooking(ctx, hour(newTestID(), next, "requested")), schedule.ErrHourBooked)
	held, err := store.ListHeld(ctx, testCenter, testTrainer, start, next.Add(time.Hour))
	require.NoError(t, err)
	assert.Len(t, held, 2)
	waiting, err := store.FindBooking(ctx, testCenter, id)
	require.NoError(t, err)
	assert.WithinDuration(t, time.Now(), waiting.Move.AskedAt, time.Minute)
	assert.True(t, waiting.AskedInTime())

	require.NoError(t, store.ConfirmMove(ctx, testCenter, id))
	got, err := store.FindBooking(ctx, testCenter, id)
	require.NoError(t, err)
	assert.True(t, got.StartsAt.Equal(next))
	assert.Equal(t, "confirmed", got.Status)
	assert.True(t, got.ComingAt.IsZero())
	assert.Nil(t, got.Move)
	require.NoError(t, store.InsertBooking(ctx, hour(newTestID(), start, "requested")), "the old hour is free")
	assert.ErrorIs(t, store.ConfirmMove(ctx, testCenter, id), schedule.ErrMoveClosed)
}

func TestAnExpiredMoveHoldsNothing(t *testing.T) {
	store := weekStore(t)
	ctx := context.Background()
	id, start := newTestID(), time.Now().UTC().Truncate(time.Hour).AddDate(0, 0, 3)
	next := start.AddDate(0, 0, 1)
	require.NoError(t, store.InsertBooking(ctx, hour(id, start, "confirmed")))
	require.NoError(t, store.AskMove(ctx, testCenter, id, next, next.Add(time.Hour), time.Now().Add(-time.Second)))
	assert.ErrorIs(t, store.ConfirmMove(ctx, testCenter, id), schedule.ErrMoveClosed)
	require.NoError(t, store.InsertBooking(ctx, hour(newTestID(), next, "requested")))
	later := next.AddDate(0, 0, 1)
	require.NoError(t, store.AskMove(ctx, testCenter, id, later, later.Add(time.Hour), start), "a new request replaces an old one")
	require.NoError(t, store.SaveOutcome(ctx, testCenter, id, testClient, schedule.StatusConfirmed, schedule.Outcome{Status: schedule.StatusCancelled}))
	require.NoError(t, store.InsertBooking(ctx, hour(newTestID(), later, "requested")), "a cancel frees the held hour")
}

func TestTwoPeopleCannotTakeOneHourAtTheSameMoment(t *testing.T) {
	store := weekStore(t)
	ctx := context.Background()
	id, start := newTestID(), time.Now().UTC().Truncate(time.Hour).AddDate(0, 0, 3)
	next := start.AddDate(0, 0, 1)
	require.NoError(t, store.InsertBooking(ctx, hour(id, start, "confirmed")))
	results := make(chan error, 8)
	for n := 0; n < 8; n++ {
		go func() {
			if n%2 == 0 {
				results <- store.AskMove(ctx, testCenter, id, next, next.Add(time.Hour), start)
				return
			}
			results <- store.InsertBooking(ctx, hour(newTestID(), next, "requested"))
		}()
	}
	won := 0
	for n := 0; n < 8; n++ {
		if err := <-results; err == nil {
			won++
		}
	}
	assert.Equal(t, 1, won)
}

func TestABookingKeepsTheRuleOfItsMoment(t *testing.T) {
	store := weekStore(t)
	ctx := context.Background()
	start := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	first, second := newTestID(), newTestID()
	require.NoError(t, store.InsertBooking(ctx, hour(first, start, "confirmed")))
	rule := schedule.Policy{CutoffHours: 24, NoShowCounts: true}
	require.NoError(t, store.SavePolicy(ctx, testCenter, testTrainer, rule))
	require.NoError(t, store.InsertBooking(ctx, hour(second, start.AddDate(0, 0, 1), "confirmed")))
	for id, want := range map[string]schedule.Policy{first: schedule.DefaultPolicy, second: rule} {
		got, err := store.FindBooking(ctx, testCenter, id)
		require.NoError(t, err)
		assert.Equal(t, want, got.Rule)
	}
}

func TestASeriesLeavesOutATakenDate(t *testing.T) {
	store := weekStore(t)
	ctx := context.Background()
	start := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	require.NoError(t, store.InsertBooking(ctx, hour(newTestID(), start, "confirmed")))
	series := port.Series{
		ID: newTestID(), FitnessCenterID: testCenter, BranchID: testBranch, TrainerUserID: testTrainer, ClientUserID: testClient,
		Weekday: 1, LocalStart: "07:00", LocalEnd: "08:00", StartsOn: "2026-11-23",
	}
	rows := []port.Booking{hour(newTestID(), start, "requested"), hour(newTestID(), start.AddDate(0, 0, 7), "requested")}
	for i := range rows {
		rows[i].SeriesID = series.ID
	}
	clashed, err := store.SaveSeries(ctx, series, rows)
	require.NoError(t, err)
	assert.Equal(t, []string{rows[0].ID}, clashed)

	again := series
	again.ID = newTestID()
	_, err = store.SaveSeries(ctx, again, []port.Booking{hour(newTestID(), start, "requested")})
	assert.ErrorIs(t, err, schedule.ErrNoFreeDates)
	var saved int
	require.NoError(t, store.pool.QueryRow(ctx, `SELECT count(*) FROM booking_series WHERE id = $1`, again.ID).Scan(&saved))
	assert.Zero(t, saved)
}
