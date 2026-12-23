package httpadapter

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vickydk/weekset-api/internal/adapter/memory"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
	reportuc "github.com/vickydk/weekset-api/internal/usecase/report"
	scheduleuc "github.com/vickydk/weekset-api/internal/usecase/schedule"
)

// A manager runs the week. Nothing they read may describe the training.
func TestAManagerReadsNoWorkoutOrHealthField(t *testing.T) {
	ctx := context.Background()
	authSvc := testAuth()
	store := memory.NewStore()
	require.NoError(t, store.CreateCenter(ctx, port.CenterDraft{CenterID: "center", BranchID: "branch", Timezone: "Asia/Jakarta"}))
	for id, role := range map[string]string{"alex": "trainer", "maya": "client", "lee": "manager"} {
		require.NoError(t, store.Create(ctx, user.User{ID: id, Email: id + "@weekset.test", DisplayName: id}))
		store.PutMemberships(id, []port.MembershipView{{Role: role, Status: "active", FitnessCenterID: "center", BranchID: "branch", Branches: []port.BranchView{{ID: "branch"}}}})
	}
	now := time.Now().UTC()
	require.NoError(t, store.InsertBooking(ctx, port.Booking{
		ID: "one", FitnessCenterID: "center", BranchID: "branch", TrainerUserID: "alex", ClientUserID: "maya",
		StartsAt: now.Add(-time.Minute), EndsAt: now.Add(time.Hour), Status: "completed",
	}))
	e := NewRouter(nil)
	MountReports(e, &reportuc.Service{Schedule: store, Centers: store, Users: store}, authSvc)
	MountBookings(e, &scheduleuc.Service{Schedule: store, Users: store, Balance: store, Training: store, Centers: store}, authSvc)
	token, err := authSvc.Issuer.Sign("lee", now)
	require.NoError(t, err)

	private := regexp.MustCompile(`note|exercise|sets|reps|load|goal|limit|balance|consent|left|score`)
	from, to := now.Add(-time.Hour).Format(time.RFC3339), now.Add(time.Hour).Format(time.RFC3339)
	for _, path := range []string{"/v1/reports/weekly", "/v1/timetable?from=" + from + "&to=" + to, "/v1/people/alex/removal-check"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code, path)
		var body any
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		for _, key := range keysOf(body) {
			assert.NotRegexp(t, private, key, path)
		}
	}
}

func keysOf(value any) []string {
	out := []string{}
	switch value := value.(type) {
	case map[string]any:
		for key, inner := range value {
			out = append(append(out, key), keysOf(inner)...)
		}
	case []any:
		for _, inner := range value {
			out = append(out, keysOf(inner)...)
		}
	}
	return out
}
