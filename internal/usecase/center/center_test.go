package center

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vickydk/weekset-api/internal/adapter/memory"
	"github.com/vickydk/weekset-api/internal/domain/membership"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
	authuc "github.com/vickydk/weekset-api/internal/usecase/auth"
)

func TestOpenCreatesTheCenterAndAnActiveAdmin(t *testing.T) {
	svc, _ := newCenter()
	session, err := svc.Open(context.Background(), OpenInput{
		IDToken: "Ada@Harbor.club", DisplayName: "Ada",
		CenterName: "Harbor Club", BranchName: "Downtown", Timezone: "Asia/Jakarta",
	})
	require.NoError(t, err)
	require.Len(t, session.Memberships, 1)
	row := session.Memberships[0]
	assert.Equal(t, "center_admin", row.Role)
	assert.Equal(t, "active", row.Status)
	assert.Equal(t, "Harbor Club", row.CenterName)
	assert.Empty(t, row.BranchID)
	require.Len(t, row.Branches, 1)
	assert.Equal(t, "Downtown", row.Branches[0].Name)
}

func TestManagerCannotAddABranch(t *testing.T) {
	svc, store := newCenter()
	store.Create(context.Background(), user.User{
		ID: "manager-1", Email: "lee@harbor.club", DisplayName: "Lee", AccountType: user.AccountManager,
	})
	store.PutMemberships("manager-1", []port.MembershipView{{
		Role: "manager", Status: "active", FitnessCenterID: "center-1", CenterName: "Harbor",
		Branches: []port.BranchView{{ID: "branch-1", Name: "Downtown"}},
	}})
	_, err := svc.AddBranch(context.Background(), "manager-1", "Kemang")
	var denied *membership.AccessError
	require.ErrorAs(t, err, &denied)
	assert.Equal(t, membership.CodeForbidden, denied.Code)
}

func TestInviteRejectsTheWrongAccount(t *testing.T) {
	svc, store := newCenter()
	session, err := svc.Open(context.Background(), OpenInput{
		IDToken: "ada@harbor.club", DisplayName: "Ada",
		CenterName: "Harbor Club", BranchName: "Downtown", Timezone: "Asia/Jakarta",
	})
	require.NoError(t, err)
	store.Create(context.Background(), user.User{
		ID: "client-1", Email: "maya@harbor.club", DisplayName: "Maya", AccountType: user.AccountClient,
	})
	_, _, _, err = svc.InviteManager(context.Background(), session.ID, "maya@harbor.club", []string{session.Memberships[0].Branches[0].ID})
	assert.EqualError(t, err, "account is not waiting as a manager")

	store.Create(context.Background(), user.User{
		ID: "manager-1", Email: "lee@harbor.club", DisplayName: "Lee", AccountType: user.AccountManager,
	})
	store.PutMemberships("manager-1", []port.MembershipView{{
		Role: "manager", Status: "active", FitnessCenterID: "other", CenterName: "Other",
	}})
	_, _, _, err = svc.InviteManager(context.Background(), session.ID, "lee@harbor.club", []string{session.Memberships[0].Branches[0].ID})
	assert.EqualError(t, err, "manager already belongs to a center")
}

func TestInviteShowsACodeOnce(t *testing.T) {
	svc, store := newCenter()
	session, err := svc.Open(context.Background(), OpenInput{
		IDToken: "ada@harbor.club", DisplayName: "Ada",
		CenterName: "Harbor Club", BranchName: "Downtown", Timezone: "Asia/Jakarta",
	})
	require.NoError(t, err)
	require.NoError(t, store.Create(context.Background(), user.User{
		ID: "manager-1", Email: "lee@harbor.club", DisplayName: "Lee", AccountType: user.AccountManager,
	}))
	id, code, expires, err := svc.InviteManager(context.Background(), session.ID, "lee@harbor.club", []string{session.Memberships[0].Branches[0].ID})
	require.NoError(t, err)
	assert.NotEmpty(t, id)
	assert.NotEmpty(t, code)
	assert.True(t, expires.After(time.Date(2026, 11, 24, 0, 0, 0, 0, time.UTC)))
}

func newCenter() (*Service, *memory.Store) {
	store := memory.NewStore()
	authSvc := &authuc.Service{Users: store, Verifier: signedIn{}}
	return &Service{
		Centers: store,
		Users:   store,
		Auth:    authSvc,
		Now:     func() time.Time { return time.Date(2026, 11, 24, 6, 0, 0, 0, time.UTC) },
	}, store
}

// signedIn reads the token as an email that Firebase knows.
type signedIn struct{}

func (signedIn) Verify(_ context.Context, token string) (port.Identity, error) {
	return port.Identity{FirebaseID: "fb-" + token, Email: token}, nil
}
