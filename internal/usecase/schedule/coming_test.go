package scheduleuc

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vickydk/weekset-api/internal/domain/membership"
	"github.com/vickydk/weekset-api/internal/domain/schedule"
	"github.com/vickydk/weekset-api/internal/domain/user"
)

func TestComingIsTheClientsAnswerAndAMoveClearsIt(t *testing.T) {
	ctx := context.Background()
	svc, store := jakartaWeek(t)
	booked(t, store, "one", jakarta(2026, time.November, 23, 7, 0))
	first, err := svc.Coming(ctx, "maya", "one", inCenter)
	require.NoError(t, err)
	at(svc, jakarta(2026, time.November, 20, 10, 0))
	second, err := svc.Coming(ctx, "maya", "one", inCenter)
	require.NoError(t, err)
	assert.Equal(t, first.ComingAt, second.ComingAt)
	_, err = svc.Coming(ctx, "alex", "one", inCenter)
	assert.ErrorIs(t, err, user.ErrNotFound)
	_, err = svc.Coming(ctx, "sam", "one", inCenter)
	assert.ErrorIs(t, err, user.ErrNotFound)

	next := jakarta(2026, time.November, 24, 6, 0)
	asked, err := svc.MoveOne(ctx, "maya", "one", next, next.Add(time.Hour), inCenter)
	require.NoError(t, err)
	assert.Equal(t, "confirmed", asked.Status, "the old hour stays until the trainer answers")
	assert.False(t, asked.ComingAt.IsZero())
	require.NotNil(t, asked.Move)
	assert.True(t, asked.Move.StartsAt.Equal(next))
	assert.True(t, asked.Move.ExpiresAt.Equal(jakarta(2026, time.November, 22, 19, 0)), "the old session's cut-off")
	assert.Equal(t, 1, notices(t, store, "alex", "move_requested"))

	moved, err := svc.ConfirmMove(ctx, "alex", "one", inCenter)
	require.NoError(t, err)
	assert.Equal(t, "confirmed", moved.Status)
	assert.True(t, moved.ComingAt.IsZero())
	assert.True(t, moved.StartsAt.Equal(next))
	assert.Nil(t, moved.Move)
	assert.Equal(t, 1, notices(t, store, "maya", "move_confirmed"))
}

func TestAMoveNeedsAnOpenHourBeforeTheCutoff(t *testing.T) {
	ctx := context.Background()
	svc, store := jakartaWeek(t)
	booked(t, store, "one", jakarta(2026, time.November, 23, 7, 0))
	booked(t, store, "two", jakarta(2026, time.November, 24, 7, 0))
	move := func(day, hour int) error {
		start := jakarta(2026, time.November, day, hour, 0)
		_, err := svc.MoveOne(ctx, "maya", "one", start, start.Add(time.Hour), inCenter)
		return err
	}
	assert.ErrorIs(t, move(24, 7), schedule.ErrHourBooked)
	var access *membership.AccessError
	assert.ErrorAs(t, move(24, 9), &access, "the trainer is not open at 09:00")
	assert.ErrorAs(t, move(19, 7), &access, "the past")

	at(svc, jakarta(2026, time.November, 22, 20, 0))
	assert.ErrorIs(t, move(25, 7), schedule.ErrMoveLate)
	assert.Equal(t, "confirmed", statusOf(t, store, "one"))
	at(svc, jakarta(2026, time.November, 23, 7, 30))
	assert.ErrorIs(t, move(25, 7), schedule.ErrCannotMove)
	_, err := svc.Coming(ctx, "maya", "one", inCenter)
	assert.ErrorIs(t, err, schedule.ErrStarted)
}
