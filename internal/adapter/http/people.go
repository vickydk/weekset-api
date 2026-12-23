package httpadapter

import (
	"net/http"
	"time"

	"github.com/go-ozzo/ozzo-validation/v4"
	"github.com/labstack/echo/v4"

	"github.com/vickydk/weekset-api/internal/domain/membership"
	_ "github.com/vickydk/weekset-api/internal/platform/apierror" // the error body in the API docs
	authuc "github.com/vickydk/weekset-api/internal/usecase/auth"
	peopleuc "github.com/vickydk/weekset-api/internal/usecase/people"
)

// MountPeople adds the roster, the code accept, and the trainer assignment.
func MountPeople(e *echo.Echo, svc *peopleuc.Service, authSvc *authuc.Service) {
	h := centerHandler{people: svc, auth: authHandler{svc: authSvc}}
	limit := newLimiter(10, time.Minute)
	e.POST("/v1/invites/accept", h.acceptInvite, limit.middleware)
	authed := e.Group("/v1", h.auth.requireUser)
	authed.POST("/assignments", h.assignTrainer)
	authed.GET("/people", h.listPeople)
	authed.POST("/people/:user_id/suspend", h.suspendPerson)
	authed.POST("/people/:user_id/restore", h.restorePerson)
	authed.DELETE("/people/:user_id", h.removePerson)
}

type codeBody struct {
	Code string `json:"code" example:"1f2e3d4c5b6a7980"`
}

func (b codeBody) Validate() error {
	return validation.ValidateStruct(&b, validation.Field(&b.Code, validation.Required))
}

// acceptInvite godoc
//
//	@Summary     Use a code from a club
//	@Description Makes the invited account a member. The error code is invite_invalid when the code does not work.
//	@Tags        People
//	@Accept      json
//	@Produce     json
//	@Param       body body codeBody true "body"
//	@Success     204
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     409 {object} apierror.ErrorResponse "Something changed meanwhile. Branch on error.code"
//	@Failure     429 {object} apierror.ErrorResponse "Too many tries. Wait a minute"
//	@Router      /v1/invites/accept [post]
func (h centerHandler) acceptInvite(c echo.Context) error {
	var body codeBody
	if err := decode(c, &body); err != nil {
		return nil
	}
	if err := h.people.Accept(c.Request().Context(), body.Code); err != nil {
		return writeCenterError(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

type assignBody struct {
	ClientUserID  string `json:"client_user_id" example:"00000000-0000-4000-8000-0000000000c1"`
	TrainerUserID string `json:"trainer_user_id" example:"00000000-0000-4000-8000-0000000000d1"`
}

func (b assignBody) Validate() error {
	return validation.ValidateStruct(&b,
		validation.Field(&b.ClientUserID, validation.Required),
		validation.Field(&b.TrainerUserID, validation.Required),
	)
}

// assignTrainer godoc
//
//	@Summary     Give a client a trainer
//	@Description Manager or center account. Sessions that are already booked stay with the trainer who has them.
//	@Tags        People
//	@Accept      json
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       body body assignBody true "body"
//	@Success     204
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     403 {object} apierror.ErrorResponse "This role cannot do this"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Router      /v1/assignments [post]
func (h centerHandler) assignTrainer(c echo.Context) error {
	var body assignBody
	if err := decode(c, &body); err != nil {
		return nil
	}
	err := h.people.Assign(c.Request().Context(), userID(c), body.ClientUserID, body.TrainerUserID, requestHeaders(c))
	if err != nil {
		return writeCenterError(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

// listPeople godoc
//
//	@Summary     The people and the open codes
//	@Description Manager or center account.
//	@Tags        People
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Success     200 {object} map[string]any
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     403 {object} apierror.ErrorResponse "This role cannot do this"
//	@Router      /v1/people [get]
func (h centerHandler) listPeople(c echo.Context) error {
	page, err := h.people.People(c.Request().Context(), userID(c), requestHeaders(c))
	if err != nil {
		return writeCenterError(c, err)
	}
	people := make([]map[string]string, 0, len(page.People))
	for _, person := range page.People {
		people = append(people, map[string]string{
			"user_id": person.UserID, "display_name": person.DisplayName, "email": person.Email,
			"role": person.Role, "status": person.Status, "branch_id": person.BranchID,
			"branch_name": person.BranchName, "trainer_name": person.TrainerName,
		})
	}
	invites := make([]map[string]string, 0, len(page.Invites))
	for _, invite := range page.Invites {
		invites = append(invites, map[string]string{
			"email": invite.Email, "role": invite.Role, "branch_name": invite.BranchName, "expires_at": invite.ExpiresAt,
		})
	}
	return c.JSON(http.StatusOK, map[string]any{"people": people, "invites": invites})
}

// suspendPerson godoc
//
//	@Summary     Suspend a person
//	@Description Manager or center account. Only this center is blocked.
//	@Tags        People
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       user_id path string true "id"
//	@Success     204
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     403 {object} apierror.ErrorResponse "This role cannot do this"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Router      /v1/people/{user_id}/suspend [post]
func (h centerHandler) suspendPerson(c echo.Context) error {
	err := h.people.Suspend(c.Request().Context(), userID(c), c.Param("user_id"), requestHeaders(c))
	if err != nil {
		return writeCenterError(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

// restorePerson godoc
//
//	@Summary     End a suspension
//	@Description Manager or center account.
//	@Tags        People
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       user_id path string true "id"
//	@Success     204
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     403 {object} apierror.ErrorResponse "This role cannot do this"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Router      /v1/people/{user_id}/restore [post]
func (h centerHandler) restorePerson(c echo.Context) error {
	err := h.people.Restore(c.Request().Context(), userID(c), c.Param("user_id"), requestHeaders(c))
	if err != nil {
		return writeCenterError(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

// removePerson godoc
//
//	@Summary     Remove a person
//	@Description Manager or center account. 409 has_sessions means a trainer still has future sessions, so open the removal checklist.
//	@Tags        People
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       user_id path string true "id"
//	@Success     204
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     403 {object} apierror.ErrorResponse "This role cannot do this"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Failure     409 {object} apierror.ErrorResponse "Something changed meanwhile. Branch on error.code"
//	@Router      /v1/people/{user_id} [delete]
func (h centerHandler) removePerson(c echo.Context) error {
	err := h.people.Remove(c.Request().Context(), userID(c), c.Param("user_id"), requestHeaders(c))
	if err != nil {
		return writeCenterError(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

func requestHeaders(c echo.Context) membership.Headers {
	return membership.Headers{
		CenterID: c.Request().Header.Get("X-Weekset-Center"),
		BranchID: c.Request().Header.Get("X-Weekset-Branch"),
	}
}
