package httpadapter

import (
	"errors"
	"net/http"
	"time"

	"github.com/go-ozzo/ozzo-validation/v4"
	"github.com/labstack/echo/v4"

	"github.com/vickydk/weekset-api/internal/domain/balance"
	"github.com/vickydk/weekset-api/internal/domain/membership"
	"github.com/vickydk/weekset-api/internal/domain/schedule"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/platform/apierror"
	authuc "github.com/vickydk/weekset-api/internal/usecase/auth"
	scheduleuc "github.com/vickydk/weekset-api/internal/usecase/schedule"
)

type availabilityHandler struct {
	svc  *scheduleuc.Service
	auth authHandler
}

// MountAvailability adds the trainer hour routes.
func MountAvailability(e *echo.Echo, svc *scheduleuc.Service, authSvc *authuc.Service) {
	h := availabilityHandler{svc: svc, auth: authHandler{svc: authSvc}}
	authed := e.Group("/v1/availability", h.auth.requireUser)
	authed.PUT("/template", h.replace)
	authed.POST("/exceptions", h.close)
	authed.DELETE("/exceptions/:id", h.reopen)
	authed.GET("", h.hours)
}

type templateBody struct {
	Windows []templateWindow `json:"windows"`
}

type templateWindow struct {
	Weekday    int    `json:"weekday" example:"1"`
	LocalStart string `json:"local_start" example:"07:00"`
	LocalEnd   string `json:"local_end" example:"08:00"`
}

func (b templateBody) Validate() error {
	return validation.ValidateStruct(&b, validation.Field(&b.Windows))
}

type exceptionBody struct {
	StartsAt time.Time `json:"starts_at" example:"2026-11-23T00:00:00Z"`
	EndsAt   time.Time `json:"ends_at" example:"2026-11-23T01:00:00Z"`
}

func (b exceptionBody) Validate() error {
	return validation.ValidateStruct(&b,
		validation.Field(&b.StartsAt, validation.Required),
		validation.Field(&b.EndsAt, validation.Required),
	)
}

// replace godoc
//
//	@Summary     Replace the weekly hours
//	@Description Trainer only. The list is the whole week, in the center's time. 0 is Sunday.
//	@Tags        Hours
//	@Accept      json
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       body body templateBody true "body"
//	@Success     204
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     403 {object} apierror.ErrorResponse "This role cannot do this"
//	@Router      /v1/availability/template [put]
func (h availabilityHandler) replace(c echo.Context) error {
	var body templateBody
	if err := decode(c, &body); err != nil {
		return err
	}
	windows := make([]scheduleuc.WindowInput, 0, len(body.Windows))
	for _, window := range body.Windows {
		windows = append(windows, scheduleuc.WindowInput{
			Weekday: window.Weekday, LocalStart: window.LocalStart, LocalEnd: window.LocalEnd,
		})
	}
	err := h.svc.ReplaceTemplate(c.Request().Context(), userID(c), windows, requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

// close godoc
//
//	@Summary     Close one hour
//	@Description Trainer only. Closes one date without changing the week.
//	@Tags        Hours
//	@Accept      json
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       body body exceptionBody true "body"
//	@Success     201 {object} map[string]any
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     403 {object} apierror.ErrorResponse "This role cannot do this"
//	@Router      /v1/availability/exceptions [post]
func (h availabilityHandler) close(c echo.Context) error {
	var body exceptionBody
	if err := decode(c, &body); err != nil {
		return err
	}
	id, err := h.svc.CloseHour(c.Request().Context(), userID(c), body.StartsAt, body.EndsAt, requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	return c.JSON(http.StatusCreated, map[string]string{"id": id})
}

// reopen godoc
//
//	@Summary     Open a closed hour again
//	@Description Trainer only.
//	@Tags        Hours
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       id path string true "id"
//	@Success     204
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Router      /v1/availability/exceptions/{id} [delete]
func (h availabilityHandler) reopen(c echo.Context) error {
	err := h.svc.ReopenHour(c.Request().Context(), userID(c), c.Param("id"), requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

// hours godoc
//
//	@Summary     Open hours
//	@Description A client reads the hours of the assigned trainer. An hour that is booked, or held by a waiting move, is left out.
//	@Tags        Hours
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       from query string true "from"
//	@Param       to query string true "to"
//	@Param       trainer_id query string false "trainer_id"
//	@Success     200 {object} map[string]any
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Router      /v1/availability [get]
func (h availabilityHandler) hours(c echo.Context) error {
	from, err := time.Parse(time.RFC3339, c.QueryParam("from"))
	if err != nil {
		apierror.Write(c.Response(), http.StatusBadRequest, "validation_error", "check the hours")
		return nil
	}
	to, err := time.Parse(time.RFC3339, c.QueryParam("to"))
	if err != nil {
		apierror.Write(c.Response(), http.StatusBadRequest, "validation_error", "check the hours")
		return nil
	}
	hours, err := h.svc.Hours(c.Request().Context(), userID(c), from, to, c.QueryParam("trainer_user_id"), requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	windows := make([]map[string]string, 0, len(hours.Windows))
	for _, window := range hours.Windows {
		windows = append(windows, map[string]string{
			"starts_at": window.Start.UTC().Format(time.RFC3339),
			"ends_at":   window.End.UTC().Format(time.RFC3339),
		})
	}
	body := map[string]any{"windows": windows}
	if hours.Trainer {
		closed := make([]map[string]string, 0, len(hours.Closed))
		for _, window := range hours.Closed {
			closed = append(closed, map[string]string{
				"id":        window.ID,
				"starts_at": window.Start.UTC().Format(time.RFC3339),
				"ends_at":   window.End.UTC().Format(time.RFC3339),
			})
		}
		template := make([]map[string]any, 0, len(hours.Template))
		for _, rule := range hours.Template {
			template = append(template, map[string]any{
				"weekday": rule.Weekday, "local_start": rule.LocalStart, "local_end": rule.LocalEnd,
			})
		}
		body["closed"] = closed
		body["template"] = template
	}
	return c.JSON(http.StatusOK, body)
}

// conflicts are requests that were fine when the app loaded and no longer are.
// The app chooses its words from the code, so a code never changes.
var conflicts = []struct {
	err  error
	code string
}{
	{schedule.ErrHourBooked, "hour_booked"},
	{schedule.ErrNoFreeDates, "no_free_dates"},
	{schedule.ErrNotWaiting, "not_waiting"},
	{schedule.ErrNotConfirmed, "not_confirmed"},
	{schedule.ErrCannotCancel, "cannot_cancel"},
	{schedule.ErrCannotMove, "cannot_move"},
	{schedule.ErrMoveWaiting, "move_waiting"},
	{schedule.ErrMoveClosed, "move_closed"},
	{schedule.ErrStarted, "session_started"},
	{schedule.ErrNotStarted, "session_not_started"},
	{schedule.ErrCannotWaive, "cannot_waive"},
	{schedule.ErrNotCovered, "not_covered"},
	{schedule.ErrHasSessions, "has_sessions"},
	{schedule.ErrChoiceMissing, "choice_missing"},
	{schedule.ErrLogExists, "log_exists"},
	{schedule.ErrLogChanged, "log_changed"},
	{schedule.ErrSoloLogged, "solo_logged"},
	{schedule.ErrSoloClosed, "solo_closed"},
	{balance.ErrStarted, "balance_started"},
	{balance.ErrNotStarted, "balance_not_started"},
}

// conflictCode is empty when the error is not a conflict.
func conflictCode(err error) string {
	for _, known := range conflicts {
		if errors.Is(err, known.err) {
			return known.code
		}
	}
	return ""
}

func writeScheduleError(c echo.Context, err error) error {
	var access *membership.AccessError
	switch {
	case errors.As(err, &access):
		apierror.Write(c.Response(), access.StatusCode(), access.Code, access.Error())
	case errors.Is(err, user.ErrUnauthorized):
		apierror.Write(c.Response(), http.StatusUnauthorized, "unauthorized", "unauthorized")
	case errors.Is(err, user.ErrNotFound):
		apierror.Write(c.Response(), http.StatusNotFound, "not_found", "not found")
	case conflictCode(err) != "":
		apierror.Write(c.Response(), http.StatusConflict, conflictCode(err), err.Error())
	default:
		apierror.Write(c.Response(), http.StatusBadRequest, "validation_error", "check the hours")
	}
	return nil
}
