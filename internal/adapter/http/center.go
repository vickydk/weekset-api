package httpadapter

import (
	"errors"
	"net/http"
	"time"

	"github.com/go-ozzo/ozzo-validation/v4"
	"github.com/go-ozzo/ozzo-validation/v4/is"
	"github.com/labstack/echo/v4"

	"github.com/vickydk/weekset-api/internal/domain/membership"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/platform/apierror"
	authuc "github.com/vickydk/weekset-api/internal/usecase/auth"
	centeruc "github.com/vickydk/weekset-api/internal/usecase/center"
	peopleuc "github.com/vickydk/weekset-api/internal/usecase/people"
)

type centerHandler struct {
	svc    *centeruc.Service
	people *peopleuc.Service
	auth   authHandler
}

// MountCenter adds center registration and the branch routes.
func MountCenter(e *echo.Echo, svc *centeruc.Service, people *peopleuc.Service, authSvc *authuc.Service) {
	h := centerHandler{svc: svc, people: people, auth: authHandler{svc: authSvc}}
	limit := newLimiter(10, time.Minute)
	e.POST("/v1/fitness-centers", h.open, limit.middleware)
	authed := e.Group("/v1", h.auth.requireUser)
	authed.POST("/branches", h.addBranch)
	authed.GET("/branches", h.listBranches)
	authed.PATCH("/fitness-centers", h.updateCenter)
	authed.PATCH("/branches/:id", h.renameBranch)
	authed.POST("/invites", h.inviteManager)
	authed.PATCH("/people/:user_id", h.replaceBranches)
}

type openCenterBody struct {
	DisplayName string `json:"display_name" example:"Maya"`
	CenterName  string `json:"center_name" example:"Harbor"`
	BranchName  string `json:"branch_name" example:"Downtown"`
	Timezone    string `json:"timezone" example:"Asia/Jakarta"`
}

func (b openCenterBody) Validate() error {
	return validation.ValidateStruct(&b,
		validation.Field(&b.DisplayName, validation.Required, validation.Length(1, 80)),
		validation.Field(&b.CenterName, validation.Required, validation.Length(1, 80)),
		validation.Field(&b.BranchName, validation.Required, validation.Length(1, 80)),
		validation.Field(&b.Timezone, validation.Required),
	)
}

// open godoc
//
//	@Summary     Open a fitness center
//	@Description Call after a Firebase sign-in that has no Weekset account yet, with the Firebase ID token. Creates the center account, the center and the first branch.
//	@Tags        Center
//	@Accept      json
//	@Produce     json
//	@Security    BearerAuth
//	@Param       body body openCenterBody true "body"
//	@Success     201 {object} meResponse
//	@Failure     400 {object} apierror.ErrorResponse "The body is not valid, or email_needed: the sign-in shares no email"
//	@Failure     401 {object} apierror.ErrorResponse "The Firebase token is missing, expired or false"
//	@Failure     409 {object} apierror.ErrorResponse "already_registered: call login. email_in_use: another account has this email"
//	@Failure     429 {object} apierror.ErrorResponse "Too many tries. Wait a minute"
//	@Failure     503 {object} apierror.ErrorResponse "The token could not be checked. Try again"
//	@Router      /v1/fitness-centers [post]
func (h centerHandler) open(c echo.Context) error {
	var body openCenterBody
	if err := decode(c, &body); err != nil {
		return nil
	}
	profile, err := h.svc.Open(c.Request().Context(), centeruc.OpenInput{
		IDToken: bearer(c), DisplayName: body.DisplayName,
		CenterName: body.CenterName, BranchName: body.BranchName, Timezone: body.Timezone,
	})
	if err != nil {
		return writeCenterError(c, err)
	}
	return c.JSON(http.StatusCreated, profileJSON(profile))
}

type nameBody struct {
	Name     string `json:"name" example:"Squat"`
	Timezone string `json:"timezone" example:"Asia/Jakarta"`
}

func (b nameBody) Validate() error { return nil }

// addBranch godoc
//
//	@Summary     Add a branch
//	@Description Center account only.
//	@Tags        Center
//	@Accept      json
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       body body nameBody true "body"
//	@Success     201 {object} map[string]any
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     403 {object} apierror.ErrorResponse "This role cannot do this"
//	@Router      /v1/branches [post]
func (h centerHandler) addBranch(c echo.Context) error {
	var body nameBody
	if err := c.Bind(&body); err != nil || body.Name == "" {
		apierror.Write(c.Response(), http.StatusBadRequest, "validation_error", "name cannot be blank")
		return nil
	}
	branch, err := h.svc.AddBranch(c.Request().Context(), userID(c), body.Name)
	if err != nil {
		return writeCenterError(c, err)
	}
	return c.JSON(http.StatusCreated, map[string]string{"id": branch.ID, "name": branch.Name})
}

// listBranches godoc
//
//	@Summary     List the branches
//	@Description Center account only.
//	@Tags        Center
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Success     200 {object} map[string]any
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     403 {object} apierror.ErrorResponse "This role cannot do this"
//	@Router      /v1/branches [get]
func (h centerHandler) listBranches(c echo.Context) error {
	branches, err := h.svc.Branches(c.Request().Context(), userID(c))
	if err != nil {
		return writeCenterError(c, err)
	}
	out := make([]map[string]string, 0, len(branches))
	for _, branch := range branches {
		out = append(out, map[string]string{"id": branch.ID, "name": branch.Name})
	}
	return c.JSON(http.StatusOK, out)
}

// updateCenter godoc
//
//	@Summary     Rename the center or change its time zone
//	@Description Center account only.
//	@Tags        Center
//	@Accept      json
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       body body nameBody true "body"
//	@Success     204
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     403 {object} apierror.ErrorResponse "This role cannot do this"
//	@Router      /v1/fitness-centers [patch]
func (h centerHandler) updateCenter(c echo.Context) error {
	var body nameBody
	if err := c.Bind(&body); err != nil {
		apierror.Write(c.Response(), http.StatusBadRequest, "invalid_request", "invalid request body")
		return nil
	}
	if err := h.svc.UpdateCenter(c.Request().Context(), userID(c), body.Name, body.Timezone); err != nil {
		return writeCenterError(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

// renameBranch godoc
//
//	@Summary     Rename a branch
//	@Description Center account only.
//	@Tags        Center
//	@Accept      json
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       id path string true "id"
//	@Param       body body nameBody true "body"
//	@Success     204
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     403 {object} apierror.ErrorResponse "This role cannot do this"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Router      /v1/branches/{id} [patch]
func (h centerHandler) renameBranch(c echo.Context) error {
	var body nameBody
	if err := c.Bind(&body); err != nil || body.Name == "" {
		apierror.Write(c.Response(), http.StatusBadRequest, "validation_error", "name cannot be blank")
		return nil
	}
	err := h.svc.RenameBranch(c.Request().Context(), userID(c), c.Param("id"), body.Name)
	if err != nil {
		return writeCenterError(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

type inviteBody struct {
	Email     string   `json:"email" example:"maya@example.com"`
	Role      string   `json:"role" example:"client"`
	BranchID  string   `json:"branch_id" example:"00000000-0000-4000-8000-0000000000b1"`
	BranchIDs []string `json:"branch_ids"`
}

func (b inviteBody) Validate() error {
	if err := validation.ValidateStruct(&b,
		validation.Field(&b.Email, validation.Required, is.EmailFormat),
		validation.Field(&b.Role, validation.Required, validation.In("manager", "trainer", "client")),
	); err != nil {
		return err
	}
	if b.Role == "manager" {
		return validation.ValidateStruct(&b,
			validation.Field(&b.BranchIDs, validation.Required, validation.Length(1, 20)),
		)
	}
	return validation.ValidateStruct(&b,
		validation.Field(&b.BranchID, validation.Required),
	)
}

// inviteManager godoc
//
//	@Summary     Invite a person
//	@Description The code is in the answer once. Show it, and do not store it.
//	@Tags        People
//	@Accept      json
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       body body inviteBody true "body"
//	@Success     201 {object} map[string]any
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     403 {object} apierror.ErrorResponse "This role cannot do this"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Failure     409 {object} apierror.ErrorResponse "Something changed meanwhile. Branch on error.code"
//	@Router      /v1/invites [post]
func (h centerHandler) inviteManager(c echo.Context) error {
	var body inviteBody
	if err := decode(c, &body); err != nil {
		return nil
	}
	var id, code string
	var expires time.Time
	var err error
	if body.Role == "manager" {
		id, code, expires, err = h.svc.InviteManager(c.Request().Context(), userID(c), body.Email, body.BranchIDs)
	} else {
		id, code, expires, err = h.people.Invite(c.Request().Context(), userID(c), body.Email, body.Role, body.BranchID, requestHeaders(c))
	}
	if err != nil {
		return writeCenterError(c, err)
	}
	return c.JSON(http.StatusCreated, map[string]string{
		"id": id, "code": code, "expires_at": expires.UTC().Format(time.RFC3339),
	})
}

type branchesBody struct {
	BranchIDs []string `json:"branch_ids"`
}

func (b branchesBody) Validate() error {
	return validation.ValidateStruct(&b,
		validation.Field(&b.BranchIDs, validation.Required, validation.Length(1, 20)),
	)
}

// replaceBranches godoc
//
//	@Summary     Choose a manager's branches
//	@Description Center account only.
//	@Tags        People
//	@Accept      json
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       user_id path string true "id"
//	@Param       body body branchesBody true "body"
//	@Success     204
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     403 {object} apierror.ErrorResponse "This role cannot do this"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Router      /v1/people/{user_id} [patch]
func (h centerHandler) replaceBranches(c echo.Context) error {
	var body branchesBody
	if err := decode(c, &body); err != nil {
		return nil
	}
	err := h.svc.ReplaceManagerBranches(c.Request().Context(), userID(c), c.Param("user_id"), body.BranchIDs)
	if err != nil {
		return writeCenterError(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

func writeCenterError(c echo.Context, err error) error {
	var access *membership.AccessError
	switch {
	case errors.As(err, &access):
		apierror.Write(c.Response(), access.StatusCode(), access.Code, access.Error())
	case errors.Is(err, user.ErrEmailInUse), errors.Is(err, user.ErrUnauthorized), errors.Is(err, user.ErrAlreadyRegistered),
		errors.Is(err, user.ErrNoEmail), errors.Is(err, user.ErrSignInUnavailable):
		return writeUseError(c, err)
	case errors.Is(err, user.ErrNotFound):
		apierror.Write(c.Response(), http.StatusNotFound, "not_found", "not found")
	case conflictCode(err) != "":
		apierror.Write(c.Response(), http.StatusConflict, conflictCode(err), err.Error())
	case errors.Is(err, peopleuc.ErrInviteExpired):
		apierror.Write(c.Response(), http.StatusBadRequest, "invite_expired", peopleuc.ErrInviteInvalid.Error())
	case errors.Is(err, peopleuc.ErrInviteUsed):
		apierror.Write(c.Response(), http.StatusBadRequest, "invite_used", peopleuc.ErrInviteInvalid.Error())
	case errors.Is(err, peopleuc.ErrInviteInvalid):
		apierror.Write(c.Response(), http.StatusBadRequest, "invite_invalid", err.Error())
	case errors.Is(err, peopleuc.ErrClientAccountOnly):
		apierror.Write(c.Response(), http.StatusConflict, "client_account_only", err.Error())
	case errors.Is(err, membership.ErrAlreadyInCenter):
		apierror.Write(c.Response(), http.StatusConflict, "already_in_center", err.Error())
	case err.Error() == "account is not waiting as a manager" || errors.Is(err, peopleuc.ErrNotWaitingTrainer) ||
		errors.Is(err, peopleuc.ErrNotWaitingClient):
		apierror.Write(c.Response(), http.StatusConflict, "account_not_waiting", err.Error())
	case err.Error() == "manager already belongs to a center" ||
		errors.Is(err, membership.ErrTrainerHasBranch) ||
		errors.Is(err, membership.ErrManagerHasCenter):
		apierror.Write(c.Response(), http.StatusConflict, "conflict", err.Error())
	default:
		apierror.Write(c.Response(), http.StatusBadRequest, "validation_error", "check the center details")
	}
	return nil
}
