//go:build integration

package postgres

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/golang-migrate/migrate/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vickydk/weekset-api/internal/domain/schedule"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

const (
	testCenter  = "00000000-0000-4000-8000-0000000000a1"
	testBranch  = "00000000-0000-4000-8000-0000000000b1"
	testClient  = "00000000-0000-4000-8000-0000000000c1"
	testTrainer = "00000000-0000-4000-8000-0000000000d1"
)

// weekStore is an empty schema with one center in Jakarta, a trainer, and a client.
func weekStore(t *testing.T) *Store {
	t.Helper()
	url := os.Getenv("DATABASE_URL")
	require.NotEmpty(t, url, "DATABASE_URL is required")
	migrator, err := migrate.New("file://"+migrationDir(t), url)
	require.NoError(t, err)
	require.NoError(t, downAll(migrator))
	require.NoError(t, migrator.Up())
	ctx := context.Background()
	store, err := NewStore(ctx, url)
	require.NoError(t, err)
	t.Cleanup(func() {
		store.Close()
		require.NoError(t, downAll(migrator))
		_, _ = migrator.Close()
	})
	for _, statement := range []string{
		`INSERT INTO fitness_centers (id, name, timezone) VALUES ('` + testCenter + `', 'Harbor', 'Asia/Jakarta')`,
		`INSERT INTO branches (id, fitness_center_id, name) VALUES ('` + testBranch + `', '` + testCenter + `', 'Downtown')`,
		`INSERT INTO users (id, email, password_hash, display_name, account_type) VALUES
			('` + testClient + `', 'maya@harbor.club', 'hash', 'Maya', 'client'),
			('` + testTrainer + `', 'alex@harbor.club', 'hash', 'Alex', 'trainer')`,
	} {
		_, err := store.pool.Exec(ctx, statement)
		require.NoError(t, err)
	}
	return store
}

func hour(id string, start time.Time, status string) port.Booking {
	return port.Booking{
		ID: id, FitnessCenterID: testCenter, BranchID: testBranch, TrainerUserID: testTrainer, ClientUserID: testClient,
		StartsAt: start, EndsAt: start.Add(time.Hour), Status: status,
	}
}

func TestListCompletedPagesFromTheNewest(t *testing.T) {
	store := weekStore(t)
	ctx := context.Background()
	start := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	ids := []string{
		"00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000002", "00000000-0000-4000-8000-000000000003",
	}
	for i, id := range ids {
		require.NoError(t, store.InsertBooking(ctx, hour(id, start.AddDate(0, 0, -20*i), "completed")))
	}
	require.NoError(t, store.InsertBooking(ctx, hour("00000000-0000-4000-8000-000000000004", start.AddDate(0, 0, -1), "cancelled")))

	rows, err := store.ListCompleted(ctx, testCenter, testClient, testTrainer, start, 5)
	require.NoError(t, err)
	require.Len(t, rows, 2, "before is exclusive and a cancelled hour is not history")
	assert.Equal(t, ids[1], rows[0].ID)
	assert.Equal(t, ids[2], rows[1].ID)

	rows, err = store.ListCompleted(ctx, testCenter, testClient, "", start.Add(time.Second), 1)
	require.NoError(t, err)
	require.Len(t, rows, 1)
	assert.Equal(t, ids[0], rows[0].ID)
}

func TestAStatusOnlyChangesFromTheExpectedOne(t *testing.T) {
	store := weekStore(t)
	ctx := context.Background()
	id := "00000000-0000-4000-8000-000000000001"
	require.NoError(t, store.InsertBooking(ctx, hour(id, time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC), "requested")))

	require.NoError(t, store.ChangeStatus(ctx, testCenter, id, []schedule.Status{schedule.StatusRequested}, schedule.StatusConfirmed))
	assert.ErrorIs(t, store.ChangeStatus(ctx, testCenter, id, []schedule.Status{schedule.StatusRequested}, schedule.StatusDeclined), schedule.ErrStatusChanged)
	assert.ErrorIs(t, store.ChangeStatus(ctx, testCenter, "00000000-0000-4000-8000-000000000009", schedule.Open, schedule.StatusCancelled), user.ErrNotFound)

	require.NoError(t, store.ChangeStatus(ctx, testCenter, id, schedule.Open, schedule.StatusCancelled))
	later := time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)
	assert.ErrorIs(t, store.MoveBooking(ctx, testCenter, id, later, later.Add(time.Hour)), schedule.ErrStatusChanged)
}

func TestASeriesIsDecidedTogether(t *testing.T) {
	store := weekStore(t)
	ctx := context.Background()
	seriesID := "00000000-0000-4000-8000-0000000000f1"
	start := time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC)
	bookings := []port.Booking{}
	for i := 0; i < 3; i++ {
		booking := hour(fmt.Sprintf("00000000-0000-4000-8000-00000000000%d", i+1), start.AddDate(0, 0, 7*i), "requested")
		booking.SeriesID = seriesID
		bookings = append(bookings, booking)
	}
	require.NoError(t, store.SaveSeries(ctx, port.Series{
		ID: seriesID, FitnessCenterID: testCenter, BranchID: testBranch, TrainerUserID: testTrainer, ClientUserID: testClient,
		Weekday: 1, LocalStart: "07:00", LocalEnd: "08:00", StartsOn: "2026-11-23",
	}, bookings))
	require.NoError(t, store.ChangeStatus(ctx, testCenter, bookings[1].ID, schedule.Open, schedule.StatusCancelled))

	changed, err := store.ChangeSeriesStatus(ctx, testCenter, seriesID, schedule.StatusRequested, schedule.StatusConfirmed)
	require.NoError(t, err)
	assert.Equal(t, 2, changed)
	found, err := store.FindBooking(ctx, testCenter, bookings[0].ID)
	require.NoError(t, err)
	assert.Equal(t, "confirmed", found.Status)
	assert.Equal(t, seriesID, found.SeriesID)
	assert.False(t, found.HasLog)
}

func TestTwoSavesAtTheSameMomentKeepOneLog(t *testing.T) {
	store := weekStore(t)
	ctx := context.Background()
	id := "00000000-0000-4000-8000-000000000001"
	require.NoError(t, store.InsertBooking(ctx, hour(id, time.Date(2026, 11, 23, 0, 0, 0, 0, time.UTC), "confirmed")))
	save := func(n int, seen time.Time) error {
		return store.SaveLog(ctx, port.SessionLog{
			ID: fmt.Sprintf("00000000-0000-4000-8000-0000000001%02d", n), BookingID: id, FitnessCenterID: testCenter,
			Note: fmt.Sprint(n), Sets: []port.SessionSet{{ExerciseName: "squat", Reps: 5, Load: "40", Unit: "kg"}},
		}, seen)
	}
	race := func(seen time.Time) (saved int, refused []error) {
		results := make(chan error, 8)
		for n := 0; n < 8; n++ {
			go func() { results <- save(n, seen) }()
		}
		for n := 0; n < 8; n++ {
			if err := <-results; err != nil {
				refused = append(refused, err)
			} else {
				saved++
			}
		}
		return saved, refused
	}

	saved, refused := race(time.Time{})
	assert.Equal(t, 1, saved)
	for _, err := range refused {
		assert.ErrorIs(t, err, schedule.ErrLogExists)
	}
	log, err := store.FindLog(ctx, testCenter, id)
	require.NoError(t, err)
	require.Len(t, log.Sets, 1)
	booking, err := store.FindBooking(ctx, testCenter, id)
	require.NoError(t, err)
	assert.Equal(t, "completed", booking.Status)
	assert.True(t, booking.HasLog)

	saved, refused = race(log.UpdatedAt)
	assert.Equal(t, 1, saved)
	for _, err := range refused {
		assert.ErrorIs(t, err, schedule.ErrLogChanged)
	}
}
