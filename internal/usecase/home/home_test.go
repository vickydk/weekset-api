package home

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vickydk/weekset-api/internal/adapter/memory"
	"github.com/vickydk/weekset-api/internal/domain/membership"
	"github.com/vickydk/weekset-api/internal/domain/schedule"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/platform/password"
	"github.com/vickydk/weekset-api/internal/platform/token"
	"github.com/vickydk/weekset-api/internal/port"
	authuc "github.com/vickydk/weekset-api/internal/usecase/auth"
	centeruc "github.com/vickydk/weekset-api/internal/usecase/center"
)

func TestANewCenterAsksForAManager(t *testing.T) {
	svc, centers := newHome()
	session, err := centers.Open(context.Background(), centeruc.OpenInput{
		Email: "ada@harbor.club", Password: "long-enough", DisplayName: "Ada",
		CenterName: "Harbor Club", BranchName: "Downtown", Timezone: "Asia/Jakarta",
	})
	require.NoError(t, err)
	card, err := svc.Home(context.Background(), session.Profile.ID, membership.Headers{})
	require.NoError(t, err)
	assert.Equal(t, "Which branch needs an owner?", card.Question)
	assert.Equal(t, "Invite a manager for Downtown.", card.EmptyTitle)
	assert.Equal(t, "Invite a manager", card.PrimaryAction)
	raw, err := json.Marshal(map[string]any{
		"question": card.Question, "empty_title": card.EmptyTitle, "sessions": card.Sessions, "branches": card.Branches,
	})
	require.NoError(t, err)
	body := string(raw)
	assert.NotContains(t, body, "note")
	assert.NotContains(t, body, "sets")
	assert.NotContains(t, body, "reps")
	assert.NotContains(t, body, "load")
}

func TestASuspendedMembershipCannotOpenHome(t *testing.T) {
	svc, _ := newHome()
	store := svc.Centers.(*memory.Store)
	require.NoError(t, store.Create(context.Background(), user.User{
		ID: "client-1", Email: "maya@harbor.club", PasswordHash: "x", DisplayName: "Maya", AccountType: user.AccountClient,
	}))
	store.PutMemberships("client-1", []port.MembershipView{{
		Role: "client", Status: "suspended", FitnessCenterID: "center-1", CenterName: "Harbor Club",
	}})
	_, err := svc.Home(context.Background(), "client-1", membership.Headers{})
	var denied *membership.AccessError
	require.ErrorAs(t, err, &denied)
	assert.Equal(t, membership.CodeMembershipSuspended, denied.Code)
}

func TestHomeShowsASoloDayOnlyWhenOneExists(t *testing.T) {
	store := memory.NewStore()
	require.NoError(t, store.Create(context.Background(), user.User{ID: "maya", Email: "maya@weekset.test", DisplayName: "Maya", AccountType: user.AccountClient}))
	require.NoError(t, store.CreateCenter(context.Background(), port.CenterDraft{CenterID: "center", BranchID: "branch", Timezone: "UTC"}))
	store.PutMemberships("maya", []port.MembershipView{{
		Role: "client", Status: "active", FitnessCenterID: "center", BranchID: "branch", CenterName: "Harbor",
	}})
	svc := &Service{Centers: store, Users: store, Schedule: store}
	empty, err := svc.Home(context.Background(), "maya", membership.Headers{CenterID: "center"})
	require.NoError(t, err)
	assert.Nil(t, empty.Solo)

	today := time.Now().UTC().Format("2006-01-02")
	_, err = store.SaveSolo(context.Background(), port.SoloPlan{
		ID: "plan", FitnessCenterID: "center", BranchID: "branch", ClientUserID: "maya", TrainerUserID: "pt",
		PlanDate: today, Items: []port.SoloItem{{Slug: "squat", Sets: 3, Reps: 8, RestSeconds: 60}},
	}, false)
	require.NoError(t, err)
	card, err := svc.Home(context.Background(), "maya", membership.Headers{CenterID: "center"})
	require.NoError(t, err)
	require.NotNil(t, card.Solo)
	assert.Equal(t, 1, card.Solo.Count)
	assert.Equal(t, "squat", card.Solo.First)
	rows, err := store.ListBookings(context.Background(), "center", "maya", "", time.Time{}, time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC))
	require.NoError(t, err)
	assert.Empty(t, rows)
}

func TestHomeUsesTheClockAndTheDayAtTheCenter(t *testing.T) {
	ctx := context.Background()
	store := memory.NewStore()
	jakarta := schedule.Zone("Asia/Jakarta")
	require.NoError(t, store.Create(ctx, user.User{ID: "maya", Email: "maya@weekset.test", DisplayName: "Maya", AccountType: user.AccountClient}))
	require.NoError(t, store.CreateCenter(ctx, port.CenterDraft{CenterID: "center", BranchID: "branch", Timezone: "Asia/Jakarta"}))
	store.PutMemberships("maya", []port.MembershipView{{
		Role: "client", Status: "active", FitnessCenterID: "center", BranchID: "branch", CenterName: "Harbor",
	}})
	for id, start := range map[string]time.Time{
		"yesterday": time.Date(2026, 11, 23, 7, 0, 0, 0, jakarta),
		"today":     time.Date(2026, 11, 24, 7, 0, 0, 0, jakarta),
		"late":      time.Date(2026, 11, 24, 20, 0, 0, 0, jakarta),
		"tomorrow":  time.Date(2026, 11, 25, 6, 0, 0, 0, jakarta),
	} {
		require.NoError(t, store.InsertBooking(ctx, port.Booking{
			ID: id, FitnessCenterID: "center", BranchID: "branch", TrainerUserID: "pt", ClientUserID: "maya",
			StartsAt: start.UTC(), EndsAt: start.Add(time.Hour).UTC(), Status: "confirmed",
		}))
	}
	for date, slug := range map[string]string{"2026-11-23": "lunge", "2026-11-24": "squat"} {
		_, err := store.SaveSolo(ctx, port.SoloPlan{
			ID: date, FitnessCenterID: "center", BranchID: "branch", ClientUserID: "maya", TrainerUserID: "pt",
			PlanDate: date, Items: []port.SoloItem{{Slug: slug, Sets: 3, Reps: 8}},
		}, false)
		require.NoError(t, err)
	}
	// 06:30 on the 24th in Jakarta is still the 23rd in UTC.
	svc := &Service{Centers: store, Users: store, Schedule: store, Now: func() time.Time {
		return time.Date(2026, 11, 24, 6, 30, 0, 0, jakarta).UTC()
	}}

	card, err := svc.Home(ctx, "maya", membership.Headers{CenterID: "center"})
	require.NoError(t, err)
	clocks := map[string]string{}
	for _, session := range card.Sessions {
		clocks[session.ID] = session.Time
	}
	assert.Equal(t, map[string]string{"today": "07:00", "late": "20:00"}, clocks)
	require.NotNil(t, card.Solo)
	assert.Equal(t, "squat", card.Solo.First)
}

func TestTheTrainerSeesRequestsForAnyDayAhead(t *testing.T) {
	ctx := context.Background()
	store := memory.NewStore()
	jakarta := schedule.Zone("Asia/Jakarta")
	require.NoError(t, store.Create(ctx, user.User{ID: "maya", Email: "maya@weekset.test", DisplayName: "Maya", AccountType: user.AccountClient}))
	require.NoError(t, store.CreateCenter(ctx, port.CenterDraft{CenterID: "center", BranchID: "branch", Timezone: "Asia/Jakarta"}))
	store.PutMemberships("pt", []port.MembershipView{{Role: "trainer", Status: "active", FitnessCenterID: "center", BranchID: "branch"}})
	store.PutMemberships("maya", []port.MembershipView{{Role: "client", Status: "active", FitnessCenterID: "center", BranchID: "branch"}})
	monday := time.Date(2026, 11, 23, 6, 0, 0, 0, jakarta)
	put := func(id, series, trainer, status string, start time.Time) {
		require.NoError(t, store.InsertBooking(ctx, port.Booking{
			ID: id, SeriesID: series, FitnessCenterID: "center", BranchID: "branch", TrainerUserID: trainer, ClientUserID: "maya",
			StartsAt: start.UTC(), EndsAt: start.Add(time.Hour).UTC(), Status: status,
		}))
	}
	put("past", "", "pt", "requested", monday.AddDate(0, 0, -7))
	put("one", "", "pt", "requested", monday.AddDate(0, 0, 3))
	put("fixed-1", "week", "pt", "requested", monday.AddDate(0, 0, 7))
	put("fixed-2", "week", "pt", "requested", monday.AddDate(0, 0, 14))
	put("sure", "", "pt", "confirmed", monday.AddDate(0, 0, 4))
	put("theirs", "", "other", "requested", monday.AddDate(0, 0, 5))
	svc := &Service{Centers: store, Users: store, Schedule: store, Now: func() time.Time { return monday.UTC() }}

	card, err := svc.Home(ctx, "pt", membership.Headers{CenterID: "center"})
	require.NoError(t, err)
	require.Len(t, card.Requests, 2)
	assert.Equal(t, "one", card.Requests[0].BookingID)
	assert.Equal(t, "week", card.Requests[1].SeriesID)
	require.Len(t, card.Requests[1].Dates, 2)
	assert.Equal(t, "2026-11-30", card.Requests[1].Dates[0].Day)
	assert.Equal(t, "06:00", card.Requests[1].Dates[0].Time)

	own, err := svc.Home(ctx, "maya", membership.Headers{CenterID: "center"})
	require.NoError(t, err)
	assert.Nil(t, own.Requests)
}

func TestTheCenterSeesHowBusyEachBranchIs(t *testing.T) {
	ctx := context.Background()
	svc, centers := newHome()
	store := svc.Users.(*memory.Store)
	svc.Schedule = store
	noon := time.Date(2026, 11, 23, 5, 0, 0, 0, time.UTC)
	svc.Now = func() time.Time { return noon }
	session, err := centers.Open(ctx, centeruc.OpenInput{
		Email: "ada@weekset.test", Password: "long-enough", DisplayName: "Ada",
		CenterName: "Harbor", BranchName: "Downtown", Timezone: "Asia/Jakarta",
	})
	require.NoError(t, err)
	member := session.Profile.Memberships[0]
	branches, err := store.ListBranches(ctx, member.FitnessCenterID)
	require.NoError(t, err)
	put := func(id, series, status string, start time.Time) {
		require.NoError(t, store.InsertBooking(ctx, port.Booking{
			ID: id, SeriesID: series, FitnessCenterID: member.FitnessCenterID, BranchID: branches[0].ID,
			TrainerUserID: "pt-" + id, ClientUserID: "maya", StartsAt: start, EndsAt: start.Add(time.Hour), Status: status,
		}))
	}
	put("sure", "", "confirmed", noon.Add(time.Hour))
	put("over", "", "completed", noon.Add(-2*time.Hour))
	put("off", "", "cancelled", noon.Add(2*time.Hour))
	put("ask", "", "requested", noon.Add(3*time.Hour))
	put("week-1", "week", "requested", noon.AddDate(0, 0, 3))
	put("week-2", "week", "requested", noon.AddDate(0, 0, 10))

	card, err := svc.Home(ctx, session.Profile.ID, membership.Headers{})
	require.NoError(t, err)
	require.Len(t, card.Branches, 1)
	assert.Equal(t, 2, card.Branches[0].SessionsToday)
	assert.Equal(t, 2, card.Branches[0].RequestsWaiting, "a fixed week is one request")
	require.NotEmpty(t, card.Sessions)
	assert.Equal(t, "Downtown", card.Sessions[0].BranchName)
}

func newHome() (*Service, *centeruc.Service) {
	store := memory.NewStore()
	hasher := password.Hasher{Time: 1, Memory: 8 * 1024, Threads: 1, KeyLen: 16}
	authSvc := &authuc.Service{
		Users: store, Tokens: store, Resets: store, Mailer: store, Hasher: hasher,
		Issuer: token.Issuer{Secret: []byte("test-secret"), TTL: 15 * time.Minute},
	}
	return &Service{Centers: store, Users: store}, &centeruc.Service{
		Centers: store, Users: store, Auth: authSvc, Hasher: hasher,
	}
}
