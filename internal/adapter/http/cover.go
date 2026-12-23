package httpadapter

import (
	"net/http"

	"github.com/go-ozzo/ozzo-validation/v4"
	"github.com/labstack/echo/v4"

	_ "github.com/vickydk/weekset-api/internal/platform/apierror" // the error body in the API docs
	"github.com/vickydk/weekset-api/internal/port"
	scheduleuc "github.com/vickydk/weekset-api/internal/usecase/schedule"
)

// mountCover adds the substitute for one session and the removal of a trainer.
func (h bookingHandler) mountCover(e *echo.Echo) {
	authed := e.Group("/v1", h.auth.requireUser)
	authed.GET("/bookings/:id/free-trainers", h.freeTrainers)
	authed.POST("/bookings/:id/substitute", h.substitute)
	authed.PUT("/bookings/:id/cover-consent", h.coverConsent)
	authed.GET("/bookings/:id/training-profile", h.sessionProfile)
	authed.GET("/people/:user_id/removal-check", h.removalCheck)
	authed.POST("/people/:user_id/offboard", h.offboard)
}

// freeTrainers godoc
//
//	@Summary     Who can take one session
//	@Description Manager or center account. Trainers of the same branch who are free at that hour.
//	@Tags        Cover
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       id path string true "id"
//	@Success     200 {object} map[string]any
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Failure     409 {object} apierror.ErrorResponse "Something changed meanwhile. Branch on error.code"
//	@Router      /v1/bookings/{id}/free-trainers [get]
func (h bookingHandler) freeTrainers(c echo.Context) error {
	people, err := h.svc.FreeTrainers(c.Request().Context(), userID(c), c.Param("id"), requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	out := make([]map[string]string, 0, len(people))
	for _, person := range people {
		out = append(out, map[string]string{"user_id": person.UserID, "display_name": person.DisplayName})
	}
	return c.JSON(http.StatusOK, map[string]any{"trainers": out})
}

type substituteBody struct {
	TrainerUserID string `json:"trainer_user_id" example:"00000000-0000-4000-8000-0000000000d1"`
}

func (b substituteBody) Validate() error {
	return validation.ValidateStruct(&b, validation.Field(&b.TrainerUserID, validation.Required))
}

// substitute godoc
//
//	@Summary     Give one session to another trainer
//	@Description Manager or center account. The client's own trainer stays the same. Everybody concerned is told. On 409 hour_booked, load the free trainers again.
//	@Tags        Cover
//	@Accept      json
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       id path string true "id"
//	@Param       body body substituteBody true "body"
//	@Success     200 {object} map[string]any
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Failure     409 {object} apierror.ErrorResponse "Something changed meanwhile. Branch on error.code"
//	@Router      /v1/bookings/{id}/substitute [post]
func (h bookingHandler) substitute(c echo.Context) error {
	var body substituteBody
	if err := decode(c, &body); err != nil {
		return nil
	}
	booking, err := h.svc.Substitute(c.Request().Context(), userID(c), c.Param("id"), body.TrainerUserID, requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	return c.JSON(http.StatusOK, timetableRow(booking))
}

type consentBody struct {
	Share *bool `json:"share" example:"true"`
}

func (b consentBody) Validate() error {
	return validation.ValidateStruct(&b, validation.Field(&b.Share, validation.NotNil))
}

// coverConsent godoc
//
//	@Summary     Answer whether the cover trainer may read
//	@Description Client only. share covers the goal, the limits and the last session. No answer means no, and the session goes ahead either way.
//	@Tags        Cover
//	@Accept      json
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       id path string true "id"
//	@Param       body body consentBody true "body"
//	@Success     200 {object} map[string]any
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Failure     409 {object} apierror.ErrorResponse "Something changed meanwhile. Branch on error.code"
//	@Router      /v1/bookings/{id}/cover-consent [put]
func (h bookingHandler) coverConsent(c echo.Context) error {
	var body consentBody
	if err := decode(c, &body); err != nil {
		return nil
	}
	booking, err := h.svc.AnswerCover(c.Request().Context(), userID(c), c.Param("id"), *body.Share, requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	return c.JSON(http.StatusOK, bookingJSON(booking))
}

// sessionProfile godoc
//
//	@Summary     Goal and limits for one session
//	@Description The trainer of the session. When shared is false the fields are empty, so tell the trainer to ask first.
//	@Tags        Cover
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       id path string true "id"
//	@Success     200 {object} map[string]any
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Router      /v1/bookings/{id}/training-profile [get]
func (h bookingHandler) sessionProfile(c echo.Context) error {
	profile, shared, err := h.svc.SessionProfile(c.Request().Context(), userID(c), c.Param("id"), requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	out := trainingJSON(profile)
	out["shared"] = shared
	return c.JSON(http.StatusOK, out)
}

// removalCheck godoc
//
//	@Summary     What a trainer still holds
//	@Description Manager or center account. Every client in the list needs a choice.
//	@Tags        Cover
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       user_id path string true "id"
//	@Success     200 {object} map[string]any
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Router      /v1/people/{user_id}/removal-check [get]
func (h bookingHandler) removalCheck(c echo.Context) error {
	left, err := h.svc.RemovalCheck(c.Request().Context(), userID(c), c.Param("user_id"), requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	clients := make([]map[string]any, 0, len(left.Clients))
	for _, client := range left.Clients {
		clients = append(clients, map[string]any{
			"user_id": client.UserID, "display_name": client.DisplayName, "sessions": client.Sessions, "fixed_weeks": client.FixedWeeks,
		})
	}
	return c.JSON(http.StatusOK, map[string]any{
		"display_name": left.Trainer.DisplayName, "clients": clients,
		"sessions": timetableRows(left.Sessions), "covers": timetableRows(left.Covers),
	})
}

type offboardBody struct {
	Clients []offboardChoice `json:"clients"`
}

type offboardChoice struct {
	ClientUserID  string `json:"client_user_id" example:"00000000-0000-4000-8000-0000000000c1"`
	Action        string `json:"action" example:"assign"`
	TrainerUserID string `json:"trainer_user_id" example:"00000000-0000-4000-8000-0000000000d1"`
}

func (b offboardBody) Validate() error { return validation.Validate(b.Clients) }

func (b offboardChoice) Validate() error {
	return validation.ValidateStruct(&b,
		validation.Field(&b.ClientUserID, validation.Required),
		validation.Field(&b.Action, validation.Required, validation.In("assign", "cancel")),
		validation.Field(&b.TrainerUserID, validation.When(b.Action == "assign", validation.Required).Else(validation.Empty)),
	)
}

// offboard godoc
//
//	@Summary     Remove a trainer
//	@Description Manager or center account. One choice for each client: assign or cancel. A session whose new trainer is busy is cancelled, and no cancel here uses a session. 409 choice_missing means the list changed, so load the check again.
//	@Tags        Cover
//	@Accept      json
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       user_id path string true "id"
//	@Param       body body offboardBody true "body"
//	@Success     200 {object} map[string]int
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Failure     409 {object} apierror.ErrorResponse "Something changed meanwhile. Branch on error.code"
//	@Router      /v1/people/{user_id}/offboard [post]
func (h bookingHandler) offboard(c echo.Context) error {
	var body offboardBody
	if err := decode(c, &body); err != nil {
		return nil
	}
	choices := make([]scheduleuc.ClientChoice, 0, len(body.Clients))
	for _, choice := range body.Clients {
		choices = append(choices, scheduleuc.ClientChoice{ClientUserID: choice.ClientUserID, TrainerUserID: choice.TrainerUserID})
	}
	done, err := h.svc.Offboard(c.Request().Context(), userID(c), c.Param("user_id"), choices, requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	return c.JSON(http.StatusOK, map[string]int{"moved": done.Moved, "cancelled": done.Cancelled})
}

// timetableRow is a session for a manager or the center account. They do not
// read the client's answer about a cover trainer.
func timetableRow(booking port.Booking) map[string]any {
	out := bookingJSON(booking)
	delete(out, "trainer_user_id")
	delete(out, "client_user_id")
	delete(out, "cover_consent")
	return out
}

func timetableRows(rows []port.Booking) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, timetableRow(row))
	}
	return out
}
