package httpadapter

import (
	"errors"
	"net/http"

	"github.com/go-ozzo/ozzo-validation/v4"
	"github.com/labstack/echo/v4"

	"github.com/vickydk/weekset-api/internal/domain/push"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/platform/apierror"
	"github.com/vickydk/weekset-api/internal/platform/logger"
	authuc "github.com/vickydk/weekset-api/internal/usecase/auth"
	pushuc "github.com/vickydk/weekset-api/internal/usecase/push"
)

type deviceHandler struct {
	svc *pushuc.Service
}

// MountDevices adds the phone's push token and the person's choices.
func MountDevices(e *echo.Echo, svc *pushuc.Service, authSvc *authuc.Service) {
	h := deviceHandler{svc: svc}
	authed := e.Group("/v1", authHandler{svc: authSvc}.requireUser)
	authed.PUT("/devices", h.save)
	authed.DELETE("/devices/:id", h.remove)
	authed.GET("/notification-settings", h.settings)
	authed.PUT("/notification-settings", h.setSettings)
}

type deviceBody struct {
	Token    string `json:"token" example:"opaque"`
	Platform string `json:"platform" example:"ios"`
	Language string `json:"language" example:"id"`
}

func (b deviceBody) Validate() error {
	return validation.ValidateStruct(&b,
		validation.Field(&b.Token, validation.Required),
		validation.Field(&b.Platform, validation.Required),
		validation.Field(&b.Language, validation.Required),
	)
}

// save godoc
//
//	@Summary     Save this phone for alerts
//	@Description Call after the person allows alerts, after sign-in, and when the token or the language changes. Keep the id for sign-out.
//	@Tags        Alerts
//	@Accept      json
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       body body deviceBody true "body"
//	@Success     200 {object} map[string]string
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Router      /v1/devices [put]
func (h deviceHandler) save(c echo.Context) error {
	var body deviceBody
	if err := decode(c, &body); err != nil {
		return nil
	}
	id, err := h.svc.SaveDevice(c.Request().Context(), userID(c), body.Token, body.Platform, body.Language)
	if err != nil {
		return writePushError(c, err)
	}
	return c.JSON(http.StatusOK, map[string]string{"id": id})
}

// remove godoc
//
//	@Summary     Stop alerts on this phone
//	@Description Call before sign-out.
//	@Tags        Alerts
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       id path string true "id"
//	@Success     204
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Router      /v1/devices/{id} [delete]
func (h deviceHandler) remove(c echo.Context) error {
	if err := h.svc.RemoveDevice(c.Request().Context(), userID(c), c.Param("id")); err != nil {
		return writePushError(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

// settings godoc
//
//	@Summary     What the person wants to hear about
//	@Description Everything is on until the person chooses.
//	@Tags        Alerts
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Success     200 {object} map[string]bool
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Router      /v1/notification-settings [get]
func (h deviceHandler) settings(c echo.Context) error {
	settings, err := h.svc.Settings(c.Request().Context(), userID(c))
	if err != nil {
		return writePushError(c, err)
	}
	return c.JSON(http.StatusOK, settingsJSON(settings))
}

type settingsBody struct {
	Requests  *bool `json:"requests" example:"true"`
	Changes   *bool `json:"changes" example:"true"`
	Reminders *bool `json:"reminders" example:"true"`
}

func (b settingsBody) Validate() error {
	return validation.ValidateStruct(&b,
		validation.Field(&b.Requests, validation.NotNil),
		validation.Field(&b.Changes, validation.NotNil),
		validation.Field(&b.Reminders, validation.NotNil),
	)
}

// setSettings godoc
//
//	@Summary     Save the choices
//	@Description Send all three. reminders are planned on the phone.
//	@Tags        Alerts
//	@Accept      json
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       body body settingsBody true "body"
//	@Success     200 {object} map[string]bool
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Router      /v1/notification-settings [put]
func (h deviceHandler) setSettings(c echo.Context) error {
	var body settingsBody
	if err := decode(c, &body); err != nil {
		return nil
	}
	settings := push.Settings{Requests: *body.Requests, Changes: *body.Changes, Reminders: *body.Reminders}
	if err := h.svc.SetSettings(c.Request().Context(), userID(c), settings); err != nil {
		return writePushError(c, err)
	}
	return c.JSON(http.StatusOK, settingsJSON(settings))
}

func settingsJSON(settings push.Settings) map[string]bool {
	return map[string]bool{"requests": settings.Requests, "changes": settings.Changes, "reminders": settings.Reminders}
}

func writePushError(c echo.Context, err error) error {
	switch {
	case errors.Is(err, push.ErrBadSettings):
		apierror.Write(c.Response(), http.StatusBadRequest, "validation_error", err.Error())
	case errors.Is(err, user.ErrNotFound):
		apierror.Write(c.Response(), http.StatusNotFound, "not_found", "not found")
	default:
		logger.Get().Error(c.Request().Context(), "devices failed", logger.Field{Key: "error", Val: err})
		apierror.Write(c.Response(), http.StatusInternalServerError, "internal_error", "unexpected error")
	}
	return nil
}
