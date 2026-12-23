package httpadapter

import (
	"net/http"

	"github.com/labstack/echo/v4"

	"github.com/vickydk/weekset-api/internal/platform/apierror"
	"github.com/vickydk/weekset-api/internal/platform/logger"
	"github.com/vickydk/weekset-api/internal/port"
	authuc "github.com/vickydk/weekset-api/internal/usecase/auth"
)

type exerciseHandler struct {
	store port.ExerciseStore
}

// MountExercises lists the twelve seeded movements. A loop, a poster or a tip
// that is not there yet is null.
func MountExercises(e *echo.Echo, store port.ExerciseStore, authSvc *authuc.Service) {
	h := exerciseHandler{store: store}
	e.GET("/v1/exercises", h.list, authHandler{svc: authSvc}.requireUser)
}

// list godoc
//
//	@Summary     The exercise library
//	@Description Twelve movements. loop_url, poster_url and cue are null until a trainer approved them.
//	@Tags        Solo day
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Success     200 {object} map[string]any
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Router      /v1/exercises [get]
func (h exerciseHandler) list(c echo.Context) error {
	found, err := h.store.ListExercises(c.Request().Context())
	if err != nil {
		logger.Get().Error(c.Request().Context(), "exercises failed", logger.Field{Key: "error", Val: err})
		apierror.Write(c.Response(), http.StatusInternalServerError, "internal_error", "unexpected error")
		return nil
	}
	rows := make([]map[string]any, 0, len(found))
	for _, movement := range found {
		var cue map[string]string
		if movement.CueEN != nil && movement.CueID != nil {
			cue = map[string]string{"en": *movement.CueEN, "id": *movement.CueID}
		}
		rows = append(rows, map[string]any{
			"slug": movement.Slug, "name": movement.Name, "loop_url": movement.LoopURL, "poster_url": movement.PosterURL, "cue": cue,
		})
	}
	return c.JSON(http.StatusOK, map[string]any{"exercises": rows})
}
