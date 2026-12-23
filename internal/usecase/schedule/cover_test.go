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

// covered is Maya's session with Alex, given to Kim. Maya trained once before
// and has a limit on her profile.
func covered(t *testing.T) (*Service, *memory.Store) {
	t.Helper()
	ctx := context.Background()
	svc, store := jakartaWeek(t)
	past := jakarta(2026, time.November, 19, 7, 0)
	booked(t, store, "past", past)
	_, err := svc.WriteLog(ctx, "alex", "past", "", []port.SessionSet{{ExerciseName: "Squat", Reps: 5, Load: "60", Unit: "kg"}}, time.Time{}, inCenter)
	require.NoError(t, err)
	_, err = svc.SetProfile(ctx, "maya", "", "Run 10 km", "Left knee", inCenter)
	require.NoError(t, err)
	booked(t, store, "one", oldHour)
	_, err = svc.Substitute(ctx, "lee", "one", "kim", inCenter)
	require.NoError(t, err)
	return svc, store
}

func TestACoverTrainerSeesOneSessionAndNothingElse(t *testing.T) {
	ctx := context.Background()
	svc, store := covered(t)
	found, err := store.FindBooking(ctx, "center", "one")
	require.NoError(t, err)
	assert.Equal(t, "kim", found.TrainerUserID)
	assert.Equal(t, "alex", found.CoverFor)
	assert.Equal(t, 1, notices(t, store, "maya", "trainer_changed"))
	assert.Equal(t, 1, notices(t, store, "kim", "cover_assigned"))
	assert.Equal(t, 1, notices(t, store, "alex", "cover_arranged"))

	draft, err := svc.Draft(ctx, "kim", "one", inCenter)
	require.NoError(t, err)
	assert.Equal(t, "empty", draft.Source)
	assert.Empty(t, draft.Log.Sets)
	assert.Empty(t, draft.Exercises)
	assert.True(t, draft.AskLimits)
	profile, shared, err := svc.SessionProfile(ctx, "kim", "one", inCenter)
	require.NoError(t, err)
	assert.False(t, shared)
	assert.Empty(t, profile)

	_, err = svc.Profile(ctx, "kim", "maya", inCenter)
	assert.ErrorIs(t, err, user.ErrNotFound)
	_, _, err = svc.Progress(ctx, "kim", "maya", inCenter)
	assert.ErrorIs(t, err, user.ErrNotFound)
	_, err = svc.ReadLog(ctx, "kim", "past", inCenter)
	assert.ErrorIs(t, err, user.ErrNotFound)
	_, _, err = svc.SessionProfile(ctx, "alex", "one", inCenter)
	assert.ErrorIs(t, err, user.ErrNotFound, "the profile of a session is for who trains it")
}

func TestTheClientDecidesWhatACoverTrainerReads(t *testing.T) {
	ctx := context.Background()
	svc, _ := covered(t)
	_, err := svc.AnswerCover(ctx, "sam", "one", true, inCenter)
	assert.ErrorIs(t, err, user.ErrNotFound)
	_, err = svc.AnswerCover(ctx, "maya", "one", true, inCenter)
	require.NoError(t, err)
	profile, shared, err := svc.SessionProfile(ctx, "kim", "one", inCenter)
	require.NoError(t, err)
	assert.True(t, shared)
	assert.Equal(t, "Left knee", profile.Limits)
	draft, err := svc.Draft(ctx, "kim", "one", inCenter)
	require.NoError(t, err)
	assert.Len(t, draft.Log.Sets, 1)
	assert.False(t, draft.AskLimits)

	_, err = svc.AnswerCover(ctx, "maya", "one", false, inCenter)
	require.NoError(t, err)
	_, shared, err = svc.SessionProfile(ctx, "kim", "one", inCenter)
	require.NoError(t, err)
	assert.False(t, shared)
}

func TestACoverEndsADayAfterTheSession(t *testing.T) {
	ctx := context.Background()
	svc, _ := covered(t)
	_, err := svc.AnswerCover(ctx, "maya", "one", true, inCenter)
	require.NoError(t, err)
	at(svc, oldHour.Add(time.Hour))
	saved, err := svc.WriteLog(ctx, "kim", "one", "Easy day", []port.SessionSet{{ExerciseName: "Squat", Reps: 5, Load: "50", Unit: "kg"}}, time.Time{}, inCenter)
	require.NoError(t, err)

	at(svc, oldHour.Add(25*time.Hour))
	_, err = svc.ReadLog(ctx, "kim", "one", inCenter)
	assert.NoError(t, err, "exactly a day after the end is still open")
	at(svc, oldHour.Add(25*time.Hour+time.Second))
	_, err = svc.ReadLog(ctx, "kim", "one", inCenter)
	assert.ErrorIs(t, err, user.ErrNotFound)
	_, err = svc.WriteLog(ctx, "kim", "one", "", nil, saved.UpdatedAt, inCenter)
	assert.ErrorIs(t, err, user.ErrNotFound)
	_, shared, err := svc.SessionProfile(ctx, "kim", "one", inCenter)
	require.NoError(t, err)
	assert.False(t, shared)
	for _, reader := range []string{"alex", "maya"} {
		log, err := svc.ReadLog(ctx, reader, "one", inCenter)
		require.NoError(t, err, reader)
		assert.Equal(t, "Easy day", log.Note)
	}
	page, err := svc.History(ctx, "alex", "maya", svc.now(), 10, inCenter)
	require.NoError(t, err)
	assert.Len(t, page.Bookings, 2)
}

func TestACancelOfACoverNeverUsesASession(t *testing.T) {
	ctx := context.Background()
	svc, store := covered(t)
	open(t, svc, 6)
	at(svc, oldHour.Add(-time.Minute))
	mine, err := svc.Booking(ctx, "maya", "one", inCenter)
	require.NoError(t, err)
	assert.Equal(t, "one", mine.ID)
	_, err = svc.Booking(ctx, "sam-client", "one", inCenter)
	assert.Error(t, err)
	preview, err := svc.PreviewCancel(ctx, "maya", "one", inCenter)
	require.NoError(t, err)
	assert.False(t, preview.Late)
	assert.False(t, preview.Counts)
	_, err = svc.Decide(ctx, "maya", "one", "cancelled", inCenter)
	require.NoError(t, err)
	assert.Equal(t, "cancelled", statusOf(t, store, "one"))
	assert.Equal(t, 6, left(t, svc))
	_, shared, err := svc.SessionProfile(ctx, "kim", "one", inCenter)
	require.NoError(t, err)
	assert.False(t, shared)
}

func TestANoShowWithoutAnAnswerDoesNotCount(t *testing.T) {
	ctx := context.Background()
	for name, answered := range map[string]bool{"no answer": false, "answered": true} {
		t.Run(name, func(t *testing.T) {
			svc, _ := covered(t)
			if answered {
				_, err := svc.AnswerCover(ctx, "maya", "one", false, inCenter)
				require.NoError(t, err)
			}
			at(svc, oldHour.Add(time.Minute))
			ended, err := svc.NoShow(ctx, "kim", "one", inCenter)
			require.NoError(t, err)
			assert.Equal(t, answered, *ended.Counts)
		})
	}
}

func TestOnlyAFreeTrainerOfTheBranchCanCover(t *testing.T) {
	ctx := context.Background()
	svc, store := jakartaWeek(t)
	booked(t, store, "one", oldHour)
	for _, caller := range []string{"alex", "maya"} {
		_, err := svc.Substitute(ctx, caller, "one", "kim", inCenter)
		assert.ErrorIs(t, err, user.ErrNotFound, caller)
	}
	free, err := svc.FreeTrainers(ctx, "lee", "one", inCenter)
	require.NoError(t, err)
	require.Len(t, free, 1)
	assert.Equal(t, "kim", free[0].UserID)

	require.NoError(t, store.InsertBooking(ctx, port.Booking{
		ID: "busy", FitnessCenterID: "center", BranchID: "branch", TrainerUserID: "kim", ClientUserID: "sam",
		StartsAt: oldHour.Add(30 * time.Minute).UTC(), EndsAt: oldHour.Add(90 * time.Minute).UTC(), Status: "confirmed",
	}))
	free, err = svc.FreeTrainers(ctx, "lee", "one", inCenter)
	require.NoError(t, err)
	assert.Empty(t, free)
	_, err = svc.Substitute(ctx, "lee", "one", "kim", inCenter)
	assert.ErrorIs(t, err, schedule.ErrHourBooked)
	_, err = svc.Substitute(ctx, "lee", "one", "sam", inCenter)
	assert.Error(t, err)
	at(svc, oldHour)
	_, err = svc.Substitute(ctx, "lee", "one", "kim", inCenter)
	assert.ErrorIs(t, err, schedule.ErrStarted)
}

func TestTheOwnTrainerCanTakeTheSessionBack(t *testing.T) {
	ctx := context.Background()
	svc, store := covered(t)
	_, err := svc.AnswerCover(ctx, "maya", "one", true, inCenter)
	require.NoError(t, err)
	back, err := svc.Substitute(ctx, "lee", "one", "alex", inCenter)
	require.NoError(t, err)
	assert.Equal(t, "alex", back.TrainerUserID)
	assert.Empty(t, back.CoverFor)
	assert.Nil(t, back.Consent)
	assert.Equal(t, 1, notices(t, store, "kim", "cover_ended"))
	assert.Equal(t, 1, notices(t, store, "alex", "cover_returned"))
	_, err = svc.Draft(ctx, "kim", "one", inCenter)
	assert.ErrorIs(t, err, user.ErrNotFound)
}

func TestOffboardMovesOrCancelsEverySession(t *testing.T) {
	ctx := context.Background()
	svc, store := jakartaWeek(t)
	open(t, svc, 6)
	booked(t, store, "one", oldHour)
	confirmed(t, "sams", "sam", newHour, store)
	week, err := svc.Repeat(ctx, "maya", oldHour.AddDate(0, 0, 2), oldHour.AddDate(0, 0, 2).Add(time.Hour), inCenter)
	require.NoError(t, err)
	// Kim is busy during Maya's first session.
	require.NoError(t, store.InsertBooking(ctx, port.Booking{
		ID: "kims", FitnessCenterID: "center", BranchID: "branch", TrainerUserID: "kim", ClientUserID: "someone",
		StartsAt: oldHour.UTC(), EndsAt: oldHour.Add(time.Hour).UTC(), Status: "confirmed",
	}))

	check, err := svc.RemovalCheck(ctx, "lee", "alex", inCenter)
	require.NoError(t, err)
	assert.Len(t, check.Clients, 2)
	assert.Len(t, check.Sessions, 2+len(week.Booked))
	_, err = svc.RemovalCheck(ctx, "alex", "kim", inCenter)
	assert.ErrorIs(t, err, user.ErrNotFound)

	_, err = svc.Offboard(ctx, "lee", "alex", []ClientChoice{{ClientUserID: "maya", TrainerUserID: "kim"}}, inCenter)
	assert.ErrorIs(t, err, schedule.ErrChoiceMissing)

	done, err := svc.Offboard(ctx, "lee", "alex", []ClientChoice{{ClientUserID: "maya", TrainerUserID: "kim"}, {ClientUserID: "sam"}}, inCenter)
	require.NoError(t, err)
	assert.Equal(t, Offboarded{Moved: len(week.Booked), Cancelled: 2}, done)
	rest, err := store.OpenOf(ctx, "center", "alex", svc.now())
	require.NoError(t, err)
	assert.Empty(t, rest, "no future booking belongs to a removed trainer")
	trainer, _, err := store.AssignedTrainer(ctx, "center", "maya")
	require.NoError(t, err)
	assert.Equal(t, "kim", trainer)
	assert.Equal(t, "cancelled", statusOf(t, store, "one"))
	assert.Equal(t, "cancelled", statusOf(t, store, "sams"))
	assert.Equal(t, 1, notices(t, store, "maya", "trainer_assigned"))
	assert.Equal(t, 1, notices(t, store, "sam", "trainer_left"))
	found, err := svc.ClientBalance(ctx, "maya", "", inCenter)
	require.NoError(t, err)
	assert.Equal(t, 6, found.Left)

	changed, err := svc.DecideSeries(ctx, "kim", week.ID, "confirmed", inCenter)
	require.NoError(t, err)
	assert.Equal(t, len(week.Booked), changed)
}

func TestOffboardGivesACoverBack(t *testing.T) {
	ctx := context.Background()
	svc, store := covered(t)
	done, err := svc.Offboard(ctx, "lee", "kim", nil, inCenter)
	require.NoError(t, err)
	assert.Equal(t, Offboarded{Moved: 1}, done)
	found, err := store.FindBooking(ctx, "center", "one")
	require.NoError(t, err)
	assert.Equal(t, "alex", found.TrainerUserID)
	assert.Empty(t, found.CoverFor)
}

func TestOffboardKeepsAnotherTrainersCover(t *testing.T) {
	ctx := context.Background()
	svc, store := covered(t)
	done, err := svc.Offboard(ctx, "lee", "alex", []ClientChoice{{ClientUserID: "maya", TrainerUserID: "kim"}, {ClientUserID: "sam"}}, inCenter)
	require.NoError(t, err)
	assert.Equal(t, 1, done.Moved)
	found, err := store.FindBooking(ctx, "center", "one")
	require.NoError(t, err)
	assert.Equal(t, "kim", found.TrainerUserID)
	assert.Empty(t, found.CoverFor, "the cover trainer is now her own trainer")
}
