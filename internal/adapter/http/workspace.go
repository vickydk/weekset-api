package httpadapter

import (
	"net/http"
	"time"

	"github.com/go-ozzo/ozzo-validation/v4"
	"github.com/go-ozzo/ozzo-validation/v4/is"
	"github.com/labstack/echo/v4"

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
	Email         string `json:"email"`
	Password      string `json:"password"`
	DisplayName   string `json:"display_name"`
	WorkplaceName string `json:"workplace_name"`
	Timezone      string `json:"timezone"`
}

func (b workspaceBody) Validate() error {
	return validation.ValidateStruct(&b,
		validation.Field(&b.Email, validation.Required, is.EmailFormat),
		validation.Field(&b.Password, validation.Required, validation.Length(8, 128)),
		validation.Field(&b.DisplayName, validation.Required, validation.Length(1, 80)),
		validation.Field(&b.WorkplaceName, validation.Required, validation.Length(1, 80)),
		validation.Field(&b.Timezone, validation.Required, validation.NotIn("Local")),
	)
}

func (h workspaceHandler) open(c echo.Context) error {
	var body workspaceBody
	if err := decode(c, &body); err != nil {
		return nil
	}
	session, err := h.centers.OpenWorkspace(c.Request().Context(), centeruc.OpenInput{
		Email: body.Email, Password: body.Password, DisplayName: body.DisplayName,
		CenterName: body.WorkplaceName, BranchName: body.WorkplaceName, Timezone: body.Timezone,
	})
	if err != nil {
		return writeCenterError(c, err)
	}
	return c.JSON(http.StatusCreated, sessionJSON(session))
}

type clientInviteBody struct {
	ClientName string `json:"client_name"`
}

func (b clientInviteBody) Validate() error {
	return validation.ValidateStruct(&b, validation.Field(&b.ClientName, validation.Required, validation.RuneLength(1, 80)))
}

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

func (h workspaceHandler) revoke(c echo.Context) error {
	if err := h.people.RevokeClientInvite(c.Request().Context(), userID(c), c.Param("id"), requestHeaders(c)); err != nil {
		return writeCenterError(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

func (h workspaceHandler) preview(c echo.Context) error {
	invite, err := h.people.PreviewClientInvite(c.Request().Context(), c.QueryParam("token"))
	if err != nil {
		return writeCenterError(c, err)
	}
	return c.JSON(http.StatusOK, map[string]string{"trainer_name": invite.TrainerName, "workplace_name": invite.CenterName})
}

type tokenBody struct {
	Token string `json:"token"`
}

func (b tokenBody) Validate() error {
	return validation.ValidateStruct(&b, validation.Field(&b.Token, validation.Required))
}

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
