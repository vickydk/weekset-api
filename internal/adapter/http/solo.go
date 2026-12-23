package httpadapter

import (
	"net/http"
	"slices"
	"time"

	"github.com/go-ozzo/ozzo-validation/v4"
	"github.com/labstack/echo/v4"

	"github.com/vickydk/weekset-api/internal/domain/exercise"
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
	ClientUserID string     `json:"client_user_id"`
	PlanDate     string     `json:"plan_date"`
	Items        []soloItem `json:"items"`
	// ReplaceLogged confirms a new plan for a day the client already logged.
	ReplaceLogged bool `json:"replace_logged"`
}

type soloItem struct {
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	Sets        int    `json:"sets"`
	Reps        int    `json:"reps"`
	RestSeconds int    `json:"rest_seconds"`
}

func (b soloBody) Validate() error {
	return validation.ValidateStruct(&b,
		validation.Field(&b.ClientUserID, validation.Required),
		validation.Field(&b.PlanDate, validation.Required),
	)
}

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

func (h soloHandler) read(c echo.Context) error {
	plan, err := h.svc.Solo(c.Request().Context(), userID(c), c.QueryParam("client_user_id"), c.QueryParam("date"), requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	return c.JSON(http.StatusOK, soloJSON(plan))
}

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

func (h soloHandler) remove(c echo.Context) error {
	err := h.svc.DeleteSolo(c.Request().Context(), userID(c), c.QueryParam("client_id"), c.QueryParam("date"), requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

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
	Note      string           `json:"note"`
	Finished  bool             `json:"finished"`
	Exercises []resultExercise `json:"exercises"`
}

type resultExercise struct {
	Name string      `json:"name"`
	Sets []resultSet `json:"sets"`
}

type resultSet struct {
	Reps int    `json:"reps"`
	Load string `json:"load"`
	Done bool   `json:"done"`
}

func (b resultBody) Validate() error { return nil }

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
