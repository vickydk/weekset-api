package scheduleuc

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/vickydk/weekset-api/internal/adapter/memory"
	"github.com/vickydk/weekset-api/internal/domain/membership"
	"github.com/vickydk/weekset-api/internal/domain/schedule"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

var inCenter = membership.Headers{CenterID: "center"}

// jakartaWeek is one center in Jakarta. Alex trains Maya and Sam. Kim is
// another trainer with no clients, and Lee is the manager.
func jakartaWeek(t *testing.T) (*Service, *memory.Store) {
	t.Helper()
	ctx := context.Background()
	store := memory.NewStore()
	people := []struct {
		id, name string
		role     user.AccountType
	}{
		{"alex", "Alex", user.AccountTrainer}, {"kim", "Kim", user.AccountTrainer},
		{"maya", "Maya", user.AccountClient}, {"sam", "Sam", user.AccountClient},
	}
	require.NoError(t, store.CreateCenter(ctx, port.CenterDraft{CenterID: "center", BranchID: "branch", Timezone: "Asia/Jakarta"}))
	for _, person := range people {
		require.NoError(t, store.Create(ctx, user.User{ID: person.id, Email: person.id + "@weekset.test", DisplayName: person.name, AccountType: person.role}))
		store.PutMemberships(person.id, []port.MembershipView{{Role: string(person.role), Status: "active", FitnessCenterID: "center", BranchID: "branch"}})
	}
	store.PutMemberships("lee", []port.MembershipView{{
		Role: "manager", Status: "active", FitnessCenterID: "center", BranchID: "branch",
		Branches: []port.BranchView{{ID: "branch", Name: "Downtown"}},
	}})
	for _, client := range []string{"maya", "sam"} {
		require.NoError(t, store.AssignTrainer(ctx, port.Assignment{FitnessCenterID: "center", BranchID: "branch", ClientUserID: client, TrainerUserID: "alex"}))
	}
	svc := &Service{Schedule: store, Users: store, Balance: store, Training: store, Centers: store}
	at(svc, jakarta(2026, time.November, 20, 9, 0))
	windows := []WindowInput{}
	for day := 0; day < 7; day++ {
		windows = append(windows,
			WindowInput{Weekday: day, LocalStart: "06:00", LocalEnd: "07:00"},
			WindowInput{Weekday: day, LocalStart: "07:00", LocalEnd: "08:00"})
	}
	require.NoError(t, svc.ReplaceTemplate(ctx, "alex", windows, inCenter))
	return svc, store
}

// at sets the server's clock.
func at(svc *Service, now time.Time) {
	svc.Now = func() time.Time { return now.UTC() }
	svc.Schedule.(*memory.Store).SetClock(svc.Now)
}

// jakarta is a wall-clock time at the center.
func jakarta(year int, month time.Month, day, hour, minute int) time.Time {
	return time.Date(year, month, day, hour, minute, 0, 0, schedule.Zone("Asia/Jakarta"))
}

// finished stores a completed hour without going through the week.
func finished(t *testing.T, store *memory.Store, id, clientID, trainerID string, start time.Time) {
	t.Helper()
	require.NoError(t, store.InsertBooking(context.Background(), port.Booking{
		ID: id, FitnessCenterID: "center", BranchID: "branch", TrainerUserID: trainerID, ClientUserID: clientID,
		StartsAt: start.UTC(), EndsAt: start.Add(time.Hour).UTC(), Status: string(schedule.StatusCompleted),
	}))
}
