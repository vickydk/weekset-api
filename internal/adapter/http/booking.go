package httpadapter

import (
	"net/http"
	"strconv"
	"time"

	"github.com/go-ozzo/ozzo-validation/v4"
	"github.com/labstack/echo/v4"

	"github.com/vickydk/weekset-api/internal/domain/schedule"
	"github.com/vickydk/weekset-api/internal/platform/apierror"
	"github.com/vickydk/weekset-api/internal/port"
	authuc "github.com/vickydk/weekset-api/internal/usecase/auth"
	scheduleuc "github.com/vickydk/weekset-api/internal/usecase/schedule"
)

type bookingHandler struct {
	svc  *scheduleuc.Service
	auth authHandler
}

// MountBookings adds the request and the caller's week.
func MountBookings(e *echo.Echo, svc *scheduleuc.Service, authSvc *authuc.Service) {
	h := bookingHandler{svc: svc, auth: authHandler{svc: authSvc}}
	authed := e.Group("/v1/bookings", h.auth.requireUser)
	authed.POST("", h.request)
	authed.GET("", h.list)
	authed.GET("/:id", h.one)
	authed.POST("/:id/confirm", h.decide(string(schedule.StatusConfirmed)))
	authed.POST("/:id/decline", h.decide(string(schedule.StatusDeclined)))
	authed.POST("/:id/cancel", h.decide(string(schedule.StatusCancelled)))
	e.GET("/v1/timetable", h.timetable, h.auth.requireUser)
	e.GET("/v1/history", h.history, h.auth.requireUser)
	series := e.Group("/v1/booking-series", h.auth.requireUser)
	series.POST("", h.repeat)
	series.POST("/:id/confirm", h.decideSeries(string(schedule.StatusConfirmed)))
	series.POST("/:id/decline", h.decideSeries(string(schedule.StatusDeclined)))
	series.POST("/:id/skip", h.skip)
	series.POST("/:id/move", h.move)
	e.GET("/v1/notifications", h.inbox, h.auth.requireUser)
	e.POST("/v1/notifications/:id/read", h.openNotice, h.auth.requireUser)
	authed.POST("/:id/coming", h.end(h.svc.Coming))
	authed.POST("/:id/move", h.moveOne)
	authed.POST("/:id/move/confirm", h.end(h.svc.ConfirmMove))
	authed.POST("/:id/move/decline", h.end(h.svc.DeclineMove))
	authed.DELETE("/:id/move", h.end(h.svc.DropMove))
	authed.PUT("/:id/log", h.writeLog)
	authed.GET("/:id/log", h.readLog)
	h.mountOutcomes(e)
	h.mountTraining(e)
	h.mountCover(e)
}

type bookingBody struct {
	StartsAt time.Time `json:"starts_at" example:"2026-11-23T00:00:00Z"`
	EndsAt   time.Time `json:"ends_at" example:"2026-11-23T01:00:00Z"`
}

func (b bookingBody) Validate() error {
	return validation.ValidateStruct(&b,
		validation.Field(&b.StartsAt, validation.Required),
		validation.Field(&b.EndsAt, validation.Required),
	)
}

// request godoc
//
//	@Summary     Ask for one hour
//	@Description Client only. The session waits for the trainer. On 409 hour_booked, load the hours again.
//	@Tags        Sessions
//	@Accept      json
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       body body bookingBody true "body"
//	@Success     201 {object} map[string]any
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     403 {object} apierror.ErrorResponse "This role cannot do this"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Failure     409 {object} apierror.ErrorResponse "Something changed meanwhile. Branch on error.code"
//	@Router      /v1/bookings [post]
func (h bookingHandler) request(c echo.Context) error {
	var body bookingBody
	if err := decode(c, &body); err != nil {
		return nil
	}
	booking, err := h.svc.Request(c.Request().Context(), userID(c), body.StartsAt, body.EndsAt, requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	return c.JSON(http.StatusCreated, bookingJSON(booking))
}

// one godoc
//
//	@Summary     One session
//	@Description The client or the trainer of the session. Open an alert or an inbox row with it.
//	@Tags        Sessions
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       id path string true "id"
//	@Success     200 {object} map[string]any
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Router      /v1/bookings/{id} [get]
func (h bookingHandler) one(c echo.Context) error {
	booking, err := h.svc.Booking(c.Request().Context(), userID(c), c.Param("id"), requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	return c.JSON(http.StatusOK, bookingJSON(booking))
}

// list godoc
//
//	@Summary     The caller's sessions in a range
//	@Description A client and a trainer read their own. cover is true when another trainer takes the session, and pending_move is a new hour that waits.
//	@Tags        Sessions
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       from query string true "from"
//	@Param       to query string true "to"
//	@Success     200 {object} map[string]any
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     403 {object} apierror.ErrorResponse "This role cannot do this"
//	@Router      /v1/bookings [get]
func (h bookingHandler) list(c echo.Context) error {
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
	rows, err := h.svc.Bookings(c.Request().Context(), userID(c), from, to, requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, bookingJSON(row))
	}
	return c.JSON(http.StatusOK, map[string]any{"bookings": out})
}

// decide godoc
//
//	@Summary     Confirm, decline or cancel
//	@Description The trainer confirms or declines a request. Either person cancels. Read cancel-preview before a cancel, and show it.
//	@Tags        Sessions
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       id path string true "id"
//	@Success     200 {object} map[string]any
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Failure     409 {object} apierror.ErrorResponse "Something changed meanwhile. Branch on error.code"
//	@Router      /v1/bookings/{id}/confirm [post]
//	@Router      /v1/bookings/{id}/decline [post]
//	@Router      /v1/bookings/{id}/cancel [post]
func (h bookingHandler) decide(status string) echo.HandlerFunc {
	return func(c echo.Context) error {
		booking, err := h.svc.Decide(c.Request().Context(), userID(c), c.Param("id"), status, requestHeaders(c))
		if err != nil {
			return writeScheduleError(c, err)
		}
		return c.JSON(http.StatusOK, bookingJSON(booking))
	}
}

// decideSeries godoc
//
//	@Summary     Confirm or decline a fixed week
//	@Description Trainer only. Answers every date that still waits.
//	@Tags        Fixed week
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       id path string true "id"
//	@Success     200 {object} map[string]any
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Failure     409 {object} apierror.ErrorResponse "Something changed meanwhile. Branch on error.code"
//	@Router      /v1/booking-series/{id}/confirm [post]
//	@Router      /v1/booking-series/{id}/decline [post]
func (h bookingHandler) decideSeries(status string) echo.HandlerFunc {
	return func(c echo.Context) error {
		changed, err := h.svc.DecideSeries(c.Request().Context(), userID(c), c.Param("id"), status, requestHeaders(c))
		if err != nil {
			return writeScheduleError(c, err)
		}
		return c.JSON(http.StatusOK, map[string]any{"id": c.Param("id"), "status": status, "changed": changed})
	}
}

// timetable godoc
//
//	@Summary     The sessions of a branch
//	@Description Manager and center account. Who, when and how it ended. Nothing about the training.
//	@Tags        Manager
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       from query string true "from"
//	@Param       to query string true "to"
//	@Success     200 {object} map[string]any
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     403 {object} apierror.ErrorResponse "This role cannot do this"
//	@Router      /v1/timetable [get]
func (h bookingHandler) timetable(c echo.Context) error {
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
	rows, err := h.svc.Timetable(c.Request().Context(), userID(c), from, to, requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	return c.JSON(http.StatusOK, map[string]any{"sessions": timetableRows(rows)})
}

// history godoc
//
//	@Summary     Finished sessions, newest first
//	@Description A client reads their own. A trainer names a client with client_id. Send next_before as before to read the next page.
//	@Tags        Sessions
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       client_id query string false "client_id"
//	@Param       before query string false "before"
//	@Param       limit query string false "limit"
//	@Success     200 {object} map[string]any
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Router      /v1/history [get]
func (h bookingHandler) history(c echo.Context) error {
	before := time.Now().UTC()
	if raw := c.QueryParam("before"); raw != "" {
		parsed, err := time.Parse(time.RFC3339, raw)
		if err != nil {
			apierror.Write(c.Response(), http.StatusBadRequest, "validation_error", "check the date")
			return nil
		}
		before = parsed
	}
	limit := 0
	if raw := c.QueryParam("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 {
			apierror.Write(c.Response(), http.StatusBadRequest, "validation_error", "check the limit")
			return nil
		}
		limit = parsed
	}
	page, err := h.svc.History(c.Request().Context(), userID(c), c.QueryParam("client_id"), before, limit, requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	out := make([]map[string]any, 0, len(page.Bookings))
	for _, row := range page.Bookings {
		out = append(out, bookingJSON(row))
	}
	next := ""
	if !page.NextBefore.IsZero() {
		next = page.NextBefore.UTC().Format(time.RFC3339Nano)
	}
	return c.JSON(http.StatusOK, map[string]any{"bookings": out, "next_before": next})
}

// repeat godoc
//
//	@Summary     Ask for the same hour for eight weeks
//	@Description Client only. Saves the free dates. conflicts lists the others with the reason not_open or already_booked, so show both. 409 no_free_dates means nothing was saved.
//	@Tags        Fixed week
//	@Accept      json
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       body body bookingBody true "body"
//	@Success     201 {object} map[string]any
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     403 {object} apierror.ErrorResponse "This role cannot do this"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Failure     409 {object} apierror.ErrorResponse "Something changed meanwhile. Branch on error.code"
//	@Router      /v1/booking-series [post]
func (h bookingHandler) repeat(c echo.Context) error {
	var body bookingBody
	if err := decode(c, &body); err != nil {
		return nil
	}
	week, err := h.svc.Repeat(c.Request().Context(), userID(c), body.StartsAt, body.EndsAt, requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	conflicts := make([]map[string]string, 0, len(week.Clashes))
	for _, clash := range week.Clashes {
		conflicts = append(conflicts, map[string]string{
			"starts_at": clash.StartsAt.Format(time.RFC3339), "ends_at": clash.EndsAt.Format(time.RFC3339), "reason": clash.Reason,
		})
	}
	return c.JSON(http.StatusCreated, map[string]any{"id": week.ID, "booked": len(week.Booked), "conflicts": conflicts})
}

type skipBody struct {
	OccurrenceOn string    `json:"occurrence_on" example:"2026-11-23"`
	StartsAt     time.Time `json:"starts_at" example:"2026-11-23T00:00:00Z"`
	EndsAt       time.Time `json:"ends_at" example:"2026-11-23T01:00:00Z"`
}

func (b skipBody) Validate() error {
	return validation.ValidateStruct(&b, validation.Field(&b.OccurrenceOn, validation.Required))
}

// skip godoc
//
//	@Summary     Skip one date of a fixed week
//	@Description Client only. The cancel rule applies to that date.
//	@Tags        Fixed week
//	@Accept      json
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       id path string true "id"
//	@Param       body body skipBody true "body"
//	@Success     204
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Failure     409 {object} apierror.ErrorResponse "Something changed meanwhile. Branch on error.code"
//	@Router      /v1/booking-series/{id}/skip [post]
func (h bookingHandler) skip(c echo.Context) error {
	var body skipBody
	if err := decode(c, &body); err != nil {
		return nil
	}
	err := h.svc.Skip(c.Request().Context(), userID(c), c.Param("id"), body.OccurrenceOn, requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

// move godoc
//
//	@Summary     Move one date of a fixed week
//	@Description Client only. Works as a move of one session.
//	@Tags        Fixed week
//	@Accept      json
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       id path string true "id"
//	@Param       body body skipBody true "body"
//	@Success     204
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Failure     409 {object} apierror.ErrorResponse "Something changed meanwhile. Branch on error.code"
//	@Router      /v1/booking-series/{id}/move [post]
func (h bookingHandler) move(c echo.Context) error {
	var body skipBody
	if err := decode(c, &body); err != nil {
		return nil
	}
	err := h.svc.Move(c.Request().Context(), userID(c), c.Param("id"), body.OccurrenceOn, body.StartsAt, body.EndsAt, requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

// moveOne godoc
//
//	@Summary     Ask for a new hour
//	@Description Client only. A request moves at once. A confirmed session keeps its hour until the trainer answers, and pending_move holds the new one until expires_at. The client can ask until the start. While asked_in_time is true, a cancel is free. 409 is move_waiting, cannot_move or hour_booked.
//	@Tags        Sessions
//	@Accept      json
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       id path string true "id"
//	@Param       body body bookingBody true "body"
//	@Success     200 {object} map[string]any
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Failure     409 {object} apierror.ErrorResponse "Something changed meanwhile. Branch on error.code"
//	@Router      /v1/bookings/{id}/move [post]
func (h bookingHandler) moveOne(c echo.Context) error {
	var body bookingBody
	if err := decode(c, &body); err != nil {
		return nil
	}
	booking, err := h.svc.MoveOne(c.Request().Context(), userID(c), c.Param("id"), body.StartsAt, body.EndsAt, requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	return c.JSON(http.StatusOK, bookingJSON(booking))
}

// inbox godoc
//
//	@Summary     The in-app updates
//	@Description Open booking_id when it is there, and client_user_id otherwise.
//	@Tags        Updates
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Success     200 {object} map[string]any
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Router      /v1/notifications [get]
func (h bookingHandler) inbox(c echo.Context) error {
	rows, err := h.svc.Inbox(c.Request().Context(), userID(c), requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, map[string]any{
			"id": row.ID, "kind": row.Kind, "booking_id": row.BookingID, "client_user_id": row.ClientUserID,
			"read": row.Read, "created_at": row.CreatedAt.UTC().Format(time.RFC3339),
		})
	}
	return c.JSON(http.StatusOK, map[string]any{"notifications": out})
}

// openNotice godoc
//
//	@Summary     Mark one update read
//	@Description Answers what to open.
//	@Tags        Updates
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       id path string true "id"
//	@Success     200 {object} map[string]string
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Router      /v1/notifications/{id}/read [post]
func (h bookingHandler) openNotice(c echo.Context) error {
	notice, err := h.svc.OpenNotice(c.Request().Context(), userID(c), c.Param("id"), requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	return c.JSON(http.StatusOK, map[string]string{
		"id": notice.ID, "kind": notice.Kind, "booking_id": notice.BookingID, "client_user_id": notice.ClientUserID,
	})
}

type logBody struct {
	Note      string        `json:"note" example:"Slow on the way down"`
	Exercises []logExercise `json:"exercises"`
	// ExpectedUpdatedAt is the updated_at of the log being edited. It is left
	// out for a first log.
	ExpectedUpdatedAt time.Time `json:"expected_updated_at" example:"2026-11-23T01:05:00.123Z"`
}

type logExercise struct {
	Name string   `json:"name" example:"Squat"`
	Sets []logSet `json:"sets"`
}

type logSet struct {
	Reps int    `json:"reps" example:"5"`
	Load string `json:"load" example:"47.5"`
	Unit string `json:"unit" example:"kg"`
}

func (b logBody) Validate() error { return nil }

// writeLog godoc
//
//	@Summary     Save the session log
//	@Description The trainer of the session. The first log completes it. Send expected_updated_at when editing. On 409 log_changed or log_exists, read the log and let the trainer choose. A load takes a dot or a comma.
//	@Tags        Session log
//	@Accept      json
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       id path string true "id"
//	@Param       body body logBody true "body"
//	@Success     200 {object} map[string]any
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Failure     409 {object} apierror.ErrorResponse "Something changed meanwhile. Branch on error.code"
//	@Router      /v1/bookings/{id}/log [put]
func (h bookingHandler) writeLog(c echo.Context) error {
	var body logBody
	if err := decode(c, &body); err != nil {
		return nil
	}
	sets := make([]port.SessionSet, 0)
	for _, exercise := range body.Exercises {
		for _, set := range exercise.Sets {
			sets = append(sets, port.SessionSet{
				ExerciseName: exercise.Name, Reps: set.Reps, Load: set.Load, Unit: set.Unit,
			})
		}
	}
	log, err := h.svc.WriteLog(c.Request().Context(), userID(c), c.Param("id"), body.Note, sets, body.ExpectedUpdatedAt, requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	return c.JSON(http.StatusOK, logJSON(log))
}

// readLog godoc
//
//	@Summary     Read the session log
//	@Description The client, the trainer of the session, and the client's own trainer after a cover. A cover trainer reads it for 24 hours after the session.
//	@Tags        Session log
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       id path string true "id"
//	@Success     200 {object} map[string]any
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     403 {object} apierror.ErrorResponse "This role cannot do this"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Router      /v1/bookings/{id}/log [get]
func (h bookingHandler) readLog(c echo.Context) error {
	log, err := h.svc.ReadLog(c.Request().Context(), userID(c), c.Param("id"), requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	return c.JSON(http.StatusOK, logJSON(log))
}

func logJSON(log port.SessionLog) map[string]any {
	exercises := map[string][]map[string]any{}
	order := []string{}
	for _, set := range log.Sets {
		if _, ok := exercises[set.ExerciseName]; !ok {
			order = append(order, set.ExerciseName)
		}
		exercises[set.ExerciseName] = append(exercises[set.ExerciseName], map[string]any{
			"reps": set.Reps, "load": set.Load, "unit": set.Unit,
		})
	}
	out := make([]map[string]any, 0, len(order))
	for _, name := range order {
		out = append(out, map[string]any{"name": name, "sets": exercises[name]})
	}
	return map[string]any{
		"booking_id": log.BookingID, "note": log.Note,
		"updated_at": log.UpdatedAt.UTC().Format(time.RFC3339Nano), "exercises": out,
	}
}

func bookingJSON(booking port.Booking) map[string]any {
	coming := ""
	if !booking.ComingAt.IsZero() {
		coming = booking.ComingAt.UTC().Format(time.RFC3339)
	}
	var move map[string]any
	if booking.Move != nil {
		move = map[string]any{
			"starts_at": booking.Move.StartsAt.UTC().Format(time.RFC3339), "ends_at": booking.Move.EndsAt.UTC().Format(time.RFC3339),
			"expires_at":    booking.Move.ExpiresAt.UTC().Format(time.RFC3339),
			"asked_in_time": booking.AskedInTime(),
		}
	}
	return map[string]any{
		"id":                   booking.ID,
		"starts_at":            booking.StartsAt.UTC().Format(time.RFC3339),
		"ends_at":              booking.EndsAt.UTC().Format(time.RFC3339),
		"status":               booking.Status,
		"client_name":          booking.ClientName,
		"trainer_name":         booking.TrainerName,
		"trainer_user_id":      booking.TrainerUserID,
		"client_user_id":       booking.ClientUserID,
		"series_id":            booking.SeriesID,
		"has_log":              booking.HasLog,
		"counts_session":       booking.Counts,
		"cancelled_by_trainer": booking.ByTrainer,
		"client_confirmed_at":  coming,
		"cancel_cutoff_hours":  booking.Rule.CutoffHours,
		"pending_move":         move,
		"cover":                booking.CoverFor != "",
		"cover_for_name":       booking.CoverForName,
		"cover_consent":        booking.Consent,
	}
}
