//go:build integration

package postgres

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/golang-migrate/migrate/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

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
