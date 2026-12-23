package httpadapter

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vickydk/weekset-api/internal/adapter/memory"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
	authuc "github.com/vickydk/weekset-api/internal/usecase/auth"
)

func TestSignInTellsTheAppWhatToDoNext(t *testing.T) {
	e := NewRouter(nil)
	MountAuth(e, testAuth(memory.NewStore()))
	ask := func(method, path, token, body string) (int, string) {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()
		e.ServeHTTP(rec, req)
		var out struct {
			Error struct{ Code string }
			Email string
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out))
		return rec.Code, out.Error.Code + out.Email
	}
	client := `{"display_name":"Maya","account_type":"client"}`
	for _, step := range []struct {
		method, path, token, body string
		status                    int
		says                      string
	}{
		{"POST", "/v1/auth/login", "", "", http.StatusUnauthorized, "unauthorized"},
		{"POST", "/v1/auth/login", "false", "", http.StatusUnauthorized, "unauthorized"},
		{"POST", "/v1/auth/login", "down", "", http.StatusServiceUnavailable, "sign_in_unavailable"},
		{"POST", "/v1/auth/login", "fb-maya", "", http.StatusNotFound, "no_account"},
		{"GET", "/v1/me", "fb-maya", "", http.StatusUnauthorized, "unauthorized"},
		{"POST", "/v1/auth/signup", "fb-maya", `{"display_name":" ","account_type":"client"}`, http.StatusBadRequest, "validation_error"},
		{"POST", "/v1/auth/signup", "fb-maya", `{"display_name":"Maya","account_type":"center"}`, http.StatusBadRequest, "validation_error"},
		{"POST", "/v1/auth/signup", "fb-maya", client, http.StatusCreated, "fb-maya@weekset.test"},
		{"POST", "/v1/auth/signup", "fb-maya", client, http.StatusConflict, "already_registered"},
		{"POST", "/v1/auth/login", "fb-maya", "", http.StatusOK, "fb-maya@weekset.test"},
		{"GET", "/v1/me", "fb-maya", "", http.StatusOK, "fb-maya@weekset.test"},
		{"GET", "/v1/me", "down", "", http.StatusServiceUnavailable, "sign_in_unavailable"},
	} {
		status, says := ask(step.method, step.path, step.token, step.body)
		assert.Equal(t, step.status, status, "%s %s %q", step.method, step.path, step.token)
		assert.Equal(t, step.says, says, "%s %s %q", step.method, step.path, step.token)
	}
}

// fakeFirebase reads a token such as "fb-maya" as that person.
type fakeFirebase struct{}

func (fakeFirebase) Verify(_ context.Context, token string) (port.Identity, error) {
	switch {
	case token == "down":
		return port.Identity{}, user.ErrSignInUnavailable
	case !strings.HasPrefix(token, "fb-"):
		return port.Identity{}, user.ErrUnauthorized
	}
	return port.Identity{FirebaseID: token, Email: token + "@weekset.test"}, nil
}

func testAuth(store *memory.Store) *authuc.Service {
	return &authuc.Service{Users: store, Verifier: fakeFirebase{}}
}
