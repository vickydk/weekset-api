package httpadapter

import (
	"net/http"
	"time"

	"github.com/go-ozzo/ozzo-validation/v4"
	"github.com/labstack/echo/v4"

	_ "github.com/vickydk/weekset-api/internal/platform/apierror" // the error body in the API docs
	"github.com/vickydk/weekset-api/internal/port"
	authuc "github.com/vickydk/weekset-api/internal/usecase/auth"
	centeruc "github.com/vickydk/weekset-api/internal/usecase/center"
	peopleuc "github.com/vickydk/weekset-api/internal/usecase/people"
)

type workspaceHandler struct {
	centers *centeruc.Service
	people  *peopleuc.Service
	linkURL string
}

// MountWorkspaces adds a trainer who starts alone, and the links they send.
// linkURL is the page the link opens, and the token is added to it. Without
// one the answer has the token and an empty link.
func MountWorkspaces(e *echo.Echo, centers *centeruc.Service, people *peopleuc.Service, authSvc *authuc.Service, linkURL string) {
	h := workspaceHandler{centers: centers, people: people, linkURL: linkURL}
	auth := authHandler{svc: authSvc}
	e.POST("/v1/trainer-workspaces", h.open, newLimiter(10, time.Minute).middleware)
	e.GET("/v1/client-invites/preview", h.preview, newLimiter(30, time.Minute).middleware)
	authed := e.Group("/v1/client-invites", auth.requireUser)
	authed.POST("", h.invite)
	authed.GET("", h.list)
	authed.DELETE("/:id", h.revoke)
	authed.POST("/accept", h.accept)
}

type workspaceBody struct {
	DisplayName   string `json:"display_name" example:"Maya"`
	WorkplaceName string `json:"workplace_name" example:"Alex Gym"`
	Timezone      string `json:"timezone" example:"Asia/Jakarta"`
}

func (b workspaceBody) Validate() error {
	return validation.ValidateStruct(&b,
		validation.Field(&b.DisplayName, validation.Required, validation.Length(1, 80)),
		validation.Field(&b.WorkplaceName, validation.Required, validation.Length(1, 80)),
		validation.Field(&b.Timezone, validation.Required, validation.NotIn("Local")),
	)
}

// open godoc
//
//	@Summary     Start as a trainer without a club
//	@Description Call after a Firebase sign-in that has no Weekset account yet, with the Firebase ID token. Creates the account, a workplace and the membership together. Take the time zone from the phone.
//	@Tags        Clients
//	@Accept      json
//	@Produce     json
//	@Security    BearerAuth
//	@Param       body body workspaceBody true "body"
//	@Success     201 {object} meResponse
//	@Failure     400 {object} apierror.ErrorResponse "The body is not valid, or email_needed: the sign-in shares no email"
//	@Failure     401 {object} apierror.ErrorResponse "The Firebase token is missing, expired or false"
//	@Failure     409 {object} apierror.ErrorResponse "already_registered: call login. email_in_use: another account has this email"
//	@Failure     429 {object} apierror.ErrorResponse "Too many tries. Wait a minute"
//	@Failure     503 {object} apierror.ErrorResponse "The token could not be checked. Try again"
//	@Router      /v1/trainer-workspaces [post]
func (h workspaceHandler) open(c echo.Context) error {
	var body workspaceBody
	if err := decode(c, &body); err != nil {
		return nil
	}
	profile, err := h.centers.OpenWorkspace(c.Request().Context(), centeruc.OpenInput{
		IDToken: bearer(c), DisplayName: body.DisplayName,
		CenterName: body.WorkplaceName, BranchName: body.WorkplaceName, Timezone: body.Timezone,
	})
	if err != nil {
		return writeCenterError(c, err)
	}
	return c.JSON(http.StatusCreated, profileJSON(profile))
}

type clientInviteBody struct {
	ClientName string `json:"client_name" example:"Maya"`
}

func (b clientInviteBody) Validate() error {
	return validation.ValidateStruct(&b, validation.Field(&b.ClientName, validation.Required, validation.RuneLength(1, 80)))
}

// invite godoc
//
//	@Summary     Make an invite for one client
//	@Description A trainer in their own workplace. token and link are in the answer once. link is empty until the domain is set, so show the token as a code.
//	@Tags        Clients
//	@Accept      json
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       body body clientInviteBody true "body"
//	@Success     201 {object} map[string]string
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Router      /v1/client-invites [post]
func (h workspaceHandler) invite(c echo.Context) error {
	var body clientInviteBody
	if err := decode(c, &body); err != nil {
		return nil
	}
	invite, token, err := h.people.InviteClient(c.Request().Context(), userID(c), body.ClientName, requestHeaders(c))
	if err != nil {
		return writeCenterError(c, err)
	}
	out := clientInviteJSON(invite)
	out["token"] = token
	out["link"] = ""
	if h.linkURL != "" {
		out["link"] = h.linkURL + "?token=" + token
	}
	return c.JSON(http.StatusCreated, out)
}

// list godoc
//
//	@Summary     The open invites
//	@Description Without the tokens.
//	@Tags        Clients
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Success     200 {object} map[string]any
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Router      /v1/client-invites [get]
func (h workspaceHandler) list(c echo.Context) error {
	invites, err := h.people.ClientInvites(c.Request().Context(), userID(c), requestHeaders(c))
	if err != nil {
		return writeCenterError(c, err)
	}
	out := make([]map[string]string, 0, len(invites))
	for _, invite := range invites {
		out = append(out, clientInviteJSON(invite))
	}
	return c.JSON(http.StatusOK, map[string]any{"invites": out})
}

// revoke godoc
//
//	@Summary     Stop an invite
//	@Description It joins nobody from now on.
//	@Tags        Clients
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       id path string true "id"
//	@Success     204
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Router      /v1/client-invites/{id} [delete]
func (h workspaceHandler) revoke(c echo.Context) error {
	if err := h.people.RevokeClientInvite(c.Request().Context(), userID(c), c.Param("id"), requestHeaders(c)); err != nil {
		return writeCenterError(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

// preview godoc
//
//	@Summary     Who an invite connects to
//	@Description Needs no account. The error code is invite_invalid, invite_expired or invite_used.
//	@Tags        Clients
//	@Produce     json
//	@Param       token query string true "token"
//	@Success     200 {object} map[string]string
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     429 {object} apierror.ErrorResponse "Too many tries. Wait a minute"
//	@Router      /v1/client-invites/preview [get]
func (h workspaceHandler) preview(c echo.Context) error {
	invite, err := h.people.PreviewClientInvite(c.Request().Context(), c.QueryParam("token"))
	if err != nil {
		return writeCenterError(c, err)
	}
	return c.JSON(http.StatusOK, map[string]string{"trainer_name": invite.TrainerName, "workplace_name": invite.CenterName})
}

type tokenBody struct {
	Token string `json:"token" example:"opaque"`
}

func (b tokenBody) Validate() error {
	return validation.ValidateStruct(&b, validation.Field(&b.Token, validation.Required))
}

// accept godoc
//
//	@Summary     Join the trainer
//	@Description Client only. 409 client_account_only means the person is signed in with another kind of account.
//	@Tags        Clients
//	@Accept      json
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       body body tokenBody true "body"
//	@Success     204
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     409 {object} apierror.ErrorResponse "Something changed meanwhile. Branch on error.code"
//	@Router      /v1/client-invites/accept [post]
func (h workspaceHandler) accept(c echo.Context) error {
	var body tokenBody
	if err := decode(c, &body); err != nil {
		return nil
	}
	if err := h.people.AcceptClientInvite(c.Request().Context(), userID(c), body.Token); err != nil {
		return writeCenterError(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

func clientInviteJSON(invite port.ClientInvite) map[string]string {
	return map[string]string{
		"id": invite.ID, "client_name": invite.ClientName, "expires_at": invite.ExpiresAt.UTC().Format(time.RFC3339),
	}
}
