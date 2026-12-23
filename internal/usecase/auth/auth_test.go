package auth

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vickydk/weekset-api/internal/adapter/memory"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

func TestAPersonSignsUpOnceAndThenLogsIn(t *testing.T) {
	ctx := context.Background()
	svc, _ := newService()

	_, err := svc.Login(ctx, "maya")
	assert.ErrorIs(t, err, user.ErrNoAccount)

	created, err := svc.Signup(ctx, SignupInput{IDToken: "maya", DisplayName: " Maya ", AccountType: user.AccountClient})
	require.NoError(t, err)
	assert.Equal(t, "maya@harbor.club", created.Email, "the email comes from the token")
	assert.Equal(t, "Maya", created.DisplayName)
	assert.Empty(t, created.Memberships)

	again, err := svc.Login(ctx, "maya")
	require.NoError(t, err)
	assert.Equal(t, created, again)
	id, err := svc.Subject(ctx, "maya")
	require.NoError(t, err)
	assert.Equal(t, created.ID, id)

	_, err = svc.Signup(ctx, SignupInput{IDToken: "maya", DisplayName: "Maya", AccountType: user.AccountTrainer})
	assert.ErrorIs(t, err, user.ErrAlreadyRegistered)
}

func TestSignupRefuses(t *testing.T) {
	for name, tc := range map[string]struct {
		token string
		kind  user.AccountType
		want  error
	}{
		"a false token":          {"forged", user.AccountClient, user.ErrUnauthorized},
		"no answer from Google":  {"unreachable", user.AccountClient, user.ErrSignInUnavailable},
		"a sign-in with no mail": {"nomail", user.AccountClient, user.ErrNoEmail},
		"a center account":       {"maya", user.AccountCenter, nil},
	} {
		t.Run(name, func(t *testing.T) {
			svc, _ := newService()
			_, err := svc.Signup(context.Background(), SignupInput{IDToken: tc.token, DisplayName: "Maya", AccountType: tc.kind})
			require.Error(t, err)
			if tc.want != nil {
				assert.ErrorIs(t, err, tc.want)
			}
		})
	}
}

func TestTwoSignInsCannotShareAnEmail(t *testing.T) {
	ctx := context.Background()
	svc, _ := newService()
	_, err := svc.Signup(ctx, SignupInput{IDToken: "maya", DisplayName: "Maya", AccountType: user.AccountClient})
	require.NoError(t, err)
	_, err = svc.Signup(ctx, SignupInput{IDToken: "other-maya", DisplayName: "Maya", AccountType: user.AccountClient})
	assert.ErrorIs(t, err, user.ErrEmailInUse)
	_, err = svc.Login(ctx, "other-maya")
	assert.ErrorIs(t, err, user.ErrNoAccount, "a confirmed email does not open an account with another sign-in")
}

func TestAnOldAccountNeedsAConfirmedEmail(t *testing.T) {
	ctx := context.Background()
	svc, store := newService()
	require.NoError(t, store.Create(ctx, user.User{ID: "old", Email: "maya@harbor.club", DisplayName: "Maya", AccountType: user.AccountClient}))

	_, err := svc.Login(ctx, "maya")
	assert.ErrorIs(t, err, user.ErrNoAccount, "anybody can type an email")
	_, err = svc.Signup(ctx, SignupInput{IDToken: "maya", DisplayName: "Maya", AccountType: user.AccountClient})
	assert.ErrorIs(t, err, user.ErrEmailInUse)

	found, err := svc.Login(ctx, "other-maya")
	require.NoError(t, err)
	assert.Equal(t, "old", found.ID)
	id, err := svc.Subject(ctx, "other-maya")
	require.NoError(t, err)
	assert.Equal(t, "old", id)
}

func TestARequestNeedsAnAccount(t *testing.T) {
	svc, _ := newService()
	for token, want := range map[string]error{
		"": user.ErrUnauthorized, "forged": user.ErrUnauthorized, "maya": user.ErrUnauthorized, "unreachable": user.ErrSignInUnavailable,
	} {
		_, err := svc.Subject(context.Background(), token)
		assert.ErrorIs(t, err, want, token)
	}
}

func TestRenameChangesOnlyTheCallersName(t *testing.T) {
	ctx := context.Background()
	svc, store := newService()
	created, err := svc.Signup(ctx, SignupInput{IDToken: "maya", DisplayName: "Maya", AccountType: user.AccountClient})
	require.NoError(t, err)
	require.NoError(t, svc.Rename(ctx, created.ID, "  Maya Chen "))
	account, err := store.FindByID(ctx, created.ID)
	require.NoError(t, err)
	assert.Equal(t, "Maya Chen", account.DisplayName)
	assert.Equal(t, "maya@harbor.club", account.Email)
	assert.ErrorIs(t, svc.Rename(ctx, "nobody", "X"), user.ErrUnauthorized)
}

// tokens stands in for Firebase.
type tokens map[string]port.Identity

func (t tokens) Verify(_ context.Context, token string) (port.Identity, error) {
	if token == "unreachable" {
		return port.Identity{}, user.ErrSignInUnavailable
	}
	person, ok := t[token]
	if !ok {
		return port.Identity{}, user.ErrUnauthorized
	}
	return person, nil
}

func newService() (*Service, *memory.Store) {
	store := memory.NewStore()
	return &Service{Users: store, Verifier: tokens{
		"maya":       {FirebaseID: "fb-maya", Email: "Maya@Harbor.club"},
		"other-maya": {FirebaseID: "fb-other", Email: "maya@harbor.club", EmailVerified: true},
		"nomail":     {FirebaseID: "fb-nomail"},
	}}, store
}
