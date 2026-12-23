package httpadapter

import (
	"net/http"
	"net/url"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/vickydk/weekset-api/internal/domain/training"
	"github.com/vickydk/weekset-api/internal/domain/user"
	_ "github.com/vickydk/weekset-api/internal/platform/apierror" // the error body in the API docs
	"github.com/vickydk/weekset-api/internal/port"
	scheduleuc "github.com/vickydk/weekset-api/internal/usecase/schedule"
)

// mountTraining adds the client page, the log draft, progress, and the profile.
func (h bookingHandler) mountTraining(e *echo.Echo) {
	authed := e.Group("/v1", h.auth.requireUser)
	authed.GET("/bookings/:id/log-draft", h.draft)
	authed.GET("/clients", h.clients)
	authed.GET("/clients/:id", h.client)
	authed.GET("/progress", h.progress)
	authed.GET("/progress/:key", h.exercise)
	authed.GET("/clients/:id/progress", h.progress)
	authed.GET("/clients/:id/progress/:key", h.exercise)
	authed.GET("/training-profile", h.profile)
	authed.PUT("/training-profile", h.setProfile)
	authed.DELETE("/training-profile", h.deleteProfile)
	authed.GET("/clients/:id/training-profile", h.profile)
	authed.PUT("/clients/:id/training-profile", h.setProfile)
}

// draft godoc
//
//	@Summary     What the session log opens with
//	@Description The trainer of the session. source is existing, last_session or empty. ask_limits is true when a cover trainer may not read the limits.
//	@Tags        Session log
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       id path string true "id"
//	@Success     200 {object} map[string]any
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Router      /v1/bookings/{id}/log-draft [get]
func (h bookingHandler) draft(c echo.Context) error {
	draft, err := h.svc.Draft(c.Request().Context(), userID(c), c.Param("id"), requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	loads := make([]map[string]any, 0, len(draft.Exercises))
	for _, exercise := range draft.Exercises {
		loads = append(loads, map[string]any{"name": exercise.Name, "load": exercise.Last().Load.String(), "reps": exercise.Last().Reps})
	}
	out := logJSON(draft.Log)
	if draft.Log.UpdatedAt.IsZero() {
		out["updated_at"] = ""
	}
	out["source"] = draft.Source
	out["last_loads"] = loads
	out["ask_limits"] = draft.AskLimits
	return c.JSON(http.StatusOK, out)
}

// clients godoc
//
//	@Summary     The trainer's clients
//	@Description Trainer only, with the next session of each.
//	@Tags        Clients
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Success     200 {object} map[string]any
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Router      /v1/clients [get]
func (h bookingHandler) clients(c echo.Context) error {
	cards, err := h.svc.ClientCards(c.Request().Context(), userID(c), requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	out := make([]map[string]any, 0, len(cards))
	for _, card := range cards {
		out = append(out, clientJSON(card))
	}
	return c.JSON(http.StatusOK, map[string]any{"clients": out})
}

// client godoc
//
//	@Summary     One client
//	@Description Trainer only, with the next and the recent sessions.
//	@Tags        Clients
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       id path string true "id"
//	@Success     200 {object} map[string]any
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Router      /v1/clients/{id} [get]
func (h bookingHandler) client(c echo.Context) error {
	card, err := h.svc.ClientPage(c.Request().Context(), userID(c), c.Param("id"), requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	recent := make([]map[string]any, 0, len(card.Recent))
	for _, row := range card.Recent {
		recent = append(recent, bookingJSON(row))
	}
	out := clientJSON(card)
	out["recent"] = recent
	return c.JSON(http.StatusOK, out)
}

func clientJSON(card scheduleuc.ClientCard) map[string]any {
	var next map[string]any
	if card.Next != nil {
		next = bookingJSON(*card.Next)
	}
	return map[string]any{"id": card.Client.UserID, "name": card.Client.DisplayName, "next_session": next}
}

// progress godoc
//
//	@Summary     Every exercise with its best load
//	@Description A client reads their own. A trainer names a client.
//	@Tags        Progress
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       id path string true "id"
//	@Success     200 {object} map[string]any
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Router      /v1/progress [get]
//	@Router      /v1/clients/{id}/progress [get]
func (h bookingHandler) progress(c echo.Context) error {
	exercises, zone, err := h.svc.Progress(c.Request().Context(), userID(c), c.Param("id"), requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	out := make([]map[string]any, 0, len(exercises))
	for _, exercise := range exercises {
		out = append(out, exerciseJSON(exercise, zone))
	}
	return c.JSON(http.StatusOK, map[string]any{"exercises": out})
}

// exercise godoc
//
//	@Summary     One exercise over time
//	@Description A client reads their own. A trainer names a client. key is exercise_key, escaped.
//	@Tags        Progress
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       key path string true "exercise_key"
//	@Param       id path string true "id"
//	@Success     200 {object} map[string]any
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Router      /v1/progress/{key} [get]
//	@Router      /v1/clients/{id}/progress/{key} [get]
func (h bookingHandler) exercise(c echo.Context) error {
	exercises, zone, err := h.svc.Progress(c.Request().Context(), userID(c), c.Param("id"), requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	key := c.Param("key")
	// A name with a slash arrives escaped, and only then does RawPath hold a value.
	if c.Request().URL.RawPath != "" {
		if key, err = url.PathUnescape(key); err != nil {
			return writeScheduleError(c, user.ErrNotFound)
		}
	}
	for _, exercise := range exercises {
		if exercise.Key != training.Key(key) {
			continue
		}
		points := make([]map[string]any, 0, len(exercise.Points))
		for _, point := range exercise.Points {
			bookingID := point.SessionID
			if point.Solo {
				bookingID = ""
			}
			points = append(points, map[string]any{
				"booking_id": bookingID, "solo": point.Solo, "date": point.StartsAt.In(zone).Format(time.DateOnly),
				"load": point.Load.String(), "reps": point.Reps,
			})
		}
		out := exerciseJSON(exercise, zone)
		out["points"] = points
		return c.JSON(http.StatusOK, out)
	}
	return writeScheduleError(c, user.ErrNotFound)
}

func exerciseJSON(exercise training.Exercise, zone *time.Location) map[string]any {
	last := exercise.Last()
	return map[string]any{
		"exercise_key": exercise.Key, "name": exercise.Name, "unit": "kg", "sessions": len(exercise.Points),
		"last_load": last.Load.String(), "best_load": exercise.Best.String(), "last_date": last.StartsAt.In(zone).Format(time.DateOnly),
	}
}

type profileBody struct {
	Goal   string `json:"goal" example:"Run 10 km"`
	Limits string `json:"limits" example:"Left knee"`
}

func (b profileBody) Validate() error { return nil }

// profile godoc
//
//	@Summary     Goal and limits
//	@Description A client reads their own. A trainer names a client. checked_on is when somebody last checked it.
//	@Tags        Goal and limits
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       id path string true "id"
//	@Success     200 {object} map[string]any
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Router      /v1/training-profile [get]
//	@Router      /v1/clients/{id}/training-profile [get]
func (h bookingHandler) profile(c echo.Context) error {
	profile, err := h.svc.Profile(c.Request().Context(), userID(c), c.Param("id"), requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	return c.JSON(http.StatusOK, trainingJSON(profile))
}

// setProfile godoc
//
//	@Summary     Save the goal and limits
//	@Description The client or the assigned trainer. Saving the same text is a new check.
//	@Tags        Goal and limits
//	@Accept      json
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       id path string true "id"
//	@Param       body body profileBody true "body"
//	@Success     200 {object} map[string]any
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Router      /v1/training-profile [put]
//	@Router      /v1/clients/{id}/training-profile [put]
func (h bookingHandler) setProfile(c echo.Context) error {
	var body profileBody
	if err := decode(c, &body); err != nil {
		return nil
	}
	profile, err := h.svc.SetProfile(c.Request().Context(), userID(c), c.Param("id"), body.Goal, body.Limits, requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	return c.JSON(http.StatusOK, trainingJSON(profile))
}

// deleteProfile godoc
//
//	@Summary     Delete the goal and limits
//	@Description Client only.
//	@Tags        Goal and limits
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Success     204
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Router      /v1/training-profile [delete]
func (h bookingHandler) deleteProfile(c echo.Context) error {
	if err := h.svc.DeleteProfile(c.Request().Context(), userID(c), requestHeaders(c)); err != nil {
		return writeScheduleError(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

func trainingJSON(profile port.TrainingProfile) map[string]any {
	return map[string]any{"goal": profile.Goal, "limits": profile.Limits, "checked_on": profile.CheckedOn}
}
