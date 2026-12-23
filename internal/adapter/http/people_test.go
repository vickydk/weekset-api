package httpadapter

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"

	"github.com/vickydk/weekset-api/internal/adapter/memory"
	peopleuc "github.com/vickydk/weekset-api/internal/usecase/people"
)

func TestAcceptRejectsAnUnknownCode(t *testing.T) {
	e := NewRouter(nil)
	store := memory.NewStore()
	MountPeople(e, &peopleuc.Service{Centers: store, Users: store}, testAuth())

	rec := postJSON(t, e, "/v1/invites/accept", map[string]string{"code": "nope"})
	assert.Equal(t, http.StatusBadRequest, rec.Code)
	assert.JSONEq(t, `{"error":{"code":"invite_invalid","message":"invite is not valid"}}`, rec.Body.String())
}

func TestAnInviteForSomebodyWithoutAnAccountHasItsOwnCode(t *testing.T) {
	for _, err := range []error{
		peopleuc.ErrNotWaitingClient, peopleuc.ErrNotWaitingTrainer,
		errors.New("account is not waiting as a manager"),
	} {
		rec := httptest.NewRecorder()
		c := echo.New().NewContext(httptest.NewRequest(http.MethodPost, "/v1/invites", nil), rec)
		assert.NoError(t, writeCenterError(c, err))
		assert.Equal(t, http.StatusConflict, rec.Code)
		assert.Contains(t, rec.Body.String(), `"account_not_waiting"`)
	}
}
