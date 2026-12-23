package httpadapter

import (
	"net/http"
	"slices"
	"time"

	"github.com/go-ozzo/ozzo-validation/v4"
	"github.com/labstack/echo/v4"

	"github.com/vickydk/weekset-api/internal/domain/exercise"
	_ "github.com/vickydk/weekset-api/internal/platform/apierror" // the error body in the API docs
	"github.com/vickydk/weekset-api/internal/port"
	authuc "github.com/vickydk/weekset-api/internal/usecase/auth"
	scheduleuc "github.com/vickydk/weekset-api/internal/usecase/schedule"
)

type soloHandler struct {
	svc  *scheduleuc.Service
	auth authHandler
}

// MountSolo adds the solo-day routes. A solo day is not a booking.
func MountSolo(e *echo.Echo, svc *scheduleuc.Service, authSvc *authuc.Service) {
	h := soloHandler{svc: svc, auth: authHandler{svc: authSvc}}
	authed := e.Group("/v1/solo-plans", h.auth.requireUser)
	authed.GET("/clients", h.clients)
	authed.POST("", h.assign)
	authed.GET("", h.read)
	authed.DELETE("", h.remove)
	authed.GET("/upcoming", h.upcoming)
	authed.PUT("/:id/log", h.writeResult)
	authed.GET("/:id/log", h.readResult)
}

type soloBody struct {
	ClientUserID string     `json:"client_user_id" example:"00000000-0000-4000-8000-0000000000c1"`
	PlanDate     string     `json:"plan_date" example:"2026-11-24"`
	Items        []soloItem `json:"items"`
	// ReplaceLogged confirms a new plan for a day the client already logged.
	ReplaceLogged bool `json:"replace_logged" example:"false"`
}

type soloItem struct {
	Slug        string `json:"slug" example:"squat"`
	Name        string `json:"name" example:"Squat"`
	Sets        int    `json:"sets" example:"3"`
	Reps        int    `json:"reps" example:"5"`
	RestSeconds int    `json:"rest_seconds" example:"60"`
}

func (b soloBody) Validate() error {
	return validation.ValidateStruct(&b,
		validation.Field(&b.ClientUserID, validation.Required),
		validation.Field(&b.PlanDate, validation.Required),
	)
}

// assign godoc
//
//	@Summary     Plan a solo day
//	@Description Trainer only. It replaces the plan of that date. 409 solo_logged means the client already logged it, so ask before sending replace_logged.
//	@Tags        Solo day
//	@Accept      json
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       body body soloBody true "body"
//	@Success     201 {object} map[string]any
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Failure     409 {object} apierror.ErrorResponse "Something changed meanwhile. Branch on error.code"
//	@Router      /v1/solo-plans [post]
func (h soloHandler) assign(c echo.Context) error {
	var body soloBody
	if err := decode(c, &body); err != nil {
		return nil
	}
	items := make([]port.SoloItem, 0, len(body.Items))
	for _, item := range body.Items {
		items = append(items, port.SoloItem{Slug: item.Slug, CustomName: item.Name, Sets: item.Sets, Reps: item.Reps, RestSeconds: item.RestSeconds})
	}
	plan, err := h.svc.AssignSolo(c.Request().Context(), userID(c), body.ClientUserID, body.PlanDate, items, body.ReplaceLogged, requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	return c.JSON(http.StatusCreated, soloJSON(plan))
}

// read godoc
//
//	@Summary     Read a solo day
//	@Description A client reads their own. A trainer names client_user_id.
//	@Tags        Solo day
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       client_user_id query string false "client_user_id"
//	@Param       date query string false "date"
//	@Success     200 {object} map[string]any
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Router      /v1/solo-plans [get]
func (h soloHandler) read(c echo.Context) error {
	plan, err := h.svc.Solo(c.Request().Context(), userID(c), c.QueryParam("client_user_id"), c.QueryParam("date"), requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	return c.JSON(http.StatusOK, soloJSON(plan))
}

// clients godoc
//
//	@Summary     Clients who can get a solo day
//	@Description Trainer only.
//	@Tags        Solo day
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Success     200 {object} map[string]any
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     403 {object} apierror.ErrorResponse "This role cannot do this"
//	@Router      /v1/solo-plans/clients [get]
func (h soloHandler) clients(c echo.Context) error {
	rows, err := h.svc.Clients(c.Request().Context(), userID(c), requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	out := make([]map[string]string, 0, len(rows))
	for _, row := range rows {
		out = append(out, map[string]string{"user_id": row.UserID, "display_name": row.DisplayName})
	}
	return c.JSON(http.StatusOK, map[string]any{"clients": out})
}

// remove godoc
//
//	@Summary     Delete a solo day
//	@Description Trainer only.
//	@Tags        Solo day
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       client_id query string true "client_id"
//	@Param       date query string true "date"
//	@Success     204
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Failure     409 {object} apierror.ErrorResponse "Something changed meanwhile. Branch on error.code"
//	@Router      /v1/solo-plans [delete]
func (h soloHandler) remove(c echo.Context) error {
	err := h.svc.DeleteSolo(c.Request().Context(), userID(c), c.QueryParam("client_id"), c.QueryParam("date"), requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

// upcoming godoc
//
//	@Summary     The next solo days
//	@Description Client only.
//	@Tags        Solo day
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Success     200 {object} map[string]any
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     403 {object} apierror.ErrorResponse "This role cannot do this"
//	@Router      /v1/solo-plans/upcoming [get]
func (h soloHandler) upcoming(c echo.Context) error {
	plans, err := h.svc.UpcomingSolo(c.Request().Context(), userID(c), requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	out := make([]map[string]any, 0, len(plans))
	for _, plan := range plans {
		out = append(out, soloJSON(plan))
	}
	return c.JSON(http.StatusOK, map[string]any{"plans": out})
}

type resultBody struct {
	Note      string           `json:"note" example:"Slow on the way down"`
	Finished  bool             `json:"finished" example:"false"`
	Exercises []resultExercise `json:"exercises"`
}

type resultExercise struct {
	Name string      `json:"name" example:"Squat"`
	Sets []resultSet `json:"sets"`
}

type resultSet struct {
	Reps int    `json:"reps" example:"5"`
	Load string `json:"load" example:"47.5"`
	Done bool   `json:"done" example:"true"`
}

func (b resultBody) Validate() error { return nil }

// writeResult godoc
//
//	@Summary     Save what the client did
//	@Description Client only. Send it again after each tick. finished tells the trainer.
//	@Tags        Solo day
//	@Accept      json
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       id path string true "id"
//	@Param       body body resultBody true "body"
//	@Success     200 {object} map[string]any
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Failure     409 {object} apierror.ErrorResponse "Something changed meanwhile. Branch on error.code"
//	@Router      /v1/solo-plans/{id}/log [put]
func (h soloHandler) writeResult(c echo.Context) error {
	var body resultBody
	if err := decode(c, &body); err != nil {
		return nil
	}
	sets := []port.SoloSet{}
	for _, exercise := range body.Exercises {
		for _, set := range exercise.Sets {
			sets = append(sets, port.SoloSet{ExerciseName: exercise.Name, Reps: set.Reps, Load: set.Load, Done: set.Done})
		}
	}
	log, err := h.svc.LogSolo(c.Request().Context(), userID(c), c.Param("id"), body.Note, sets, body.Finished, requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	return c.JSON(http.StatusOK, resultJSON(log))
}

// readResult godoc
//
//	@Summary     Read what the client did
//	@Description The client and the assigned trainer.
//	@Tags        Solo day
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       id path string true "id"
//	@Success     200 {object} map[string]any
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Router      /v1/solo-plans/{id}/log [get]
func (h soloHandler) readResult(c echo.Context) error {
	log, err := h.svc.SoloResult(c.Request().Context(), userID(c), c.Param("id"), requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	return c.JSON(http.StatusOK, resultJSON(log))
}

// resultJSON counts an exercise as done when every set of it was ticked.
func resultJSON(log port.SoloLog) map[string]any {
	exercises := []resultExercise{}
	at := map[string]int{}
	for _, set := range log.Sets {
		i, ok := at[set.ExerciseName]
		if !ok {
			i = len(exercises)
			at[set.ExerciseName] = i
			exercises = append(exercises, resultExercise{Name: set.ExerciseName})
		}
		exercises[i].Sets = append(exercises[i].Sets, resultSet{Reps: set.Reps, Load: set.Load, Done: set.Done})
	}
	done := 0
	for _, exercise := range exercises {
		if !slices.ContainsFunc(exercise.Sets, func(set resultSet) bool { return !set.Done }) {
			done++
		}
	}
	return map[string]any{
		"plan_id": log.PlanID, "note": log.Note, "finished": log.Finished, "exercises": exercises,
		"exercises_done": done, "exercises_total": len(exercises), "updated_at": log.UpdatedAt.UTC().Format(time.RFC3339Nano),
	}
}

func soloJSON(plan port.SoloPlan) map[string]any {
	items := make([]map[string]any, 0, len(plan.Items))
	for _, item := range plan.Items {
		items = append(items, map[string]any{
			"slug": item.Slug, "name": movementName(item), "sets": item.Sets, "reps": item.Reps, "rest_seconds": item.RestSeconds,
		})
	}
	return map[string]any{"id": plan.ID, "logged": plan.Logged, "plan_date": plan.PlanDate, "items": items}
}

func movementName(item port.SoloItem) string {
	for _, movement := range exercise.Catalog {
		if movement.Slug == item.Slug {
			return movement.Name
		}
	}
	return item.CustomName
}
