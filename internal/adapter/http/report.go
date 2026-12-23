package httpadapter

import (
	"net/http"
	"time"

	"github.com/labstack/echo/v4"

	_ "github.com/vickydk/weekset-api/internal/platform/apierror" // the error body in the API docs
	authuc "github.com/vickydk/weekset-api/internal/usecase/auth"
	reportuc "github.com/vickydk/weekset-api/internal/usecase/report"
)

// MountReports adds the week in counts for a manager and the center account.
func MountReports(e *echo.Echo, svc *reportuc.Service, authSvc *authuc.Service) {
	h := reportHandler{svc: svc}
	e.GET("/v1/reports/weekly", h.weekly, authHandler{svc: authSvc}.requireUser)
}

type reportHandler struct {
	svc *reportuc.Service
}

// weekly godoc
//
//	@Summary     The week in counts
//	@Description Manager for the selected branch. The center account for every branch, or the one in X-Weekset-Branch. week_start is a Monday. sessions are the rows behind the totals. A trainer and a client get 404.
//	@Tags        Manager
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       week_start query string false "week_start"
//	@Success     200 {object} map[string]any
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Router      /v1/reports/weekly [get]
func (h reportHandler) weekly(c echo.Context) error {
	week, err := h.svc.Weekly(c.Request().Context(), userID(c), c.QueryParam("week_start"), requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	trainers := make([]map[string]any, 0, len(week.Trainers))
	for _, trainer := range week.Trainers {
		trainers = append(trainers, map[string]any{"name": trainer.Name, "totals": totalsJSON(trainer.Totals)})
	}
	// A session here is who, when and how it ended. Nothing about the training.
	sessions := make([]map[string]any, 0, len(week.Sessions))
	for _, row := range week.Sessions {
		sessions = append(sessions, map[string]any{
			"id": row.ID, "starts_at": row.StartsAt.UTC().Format(time.RFC3339), "ends_at": row.EndsAt.UTC().Format(time.RFC3339),
			"status": row.Status, "client_name": row.ClientName, "trainer_name": row.TrainerName,
		})
	}
	quiet := make([]map[string]string, 0, len(week.Quiet))
	for _, client := range week.Quiet {
		last := ""
		if !client.LastSession.IsZero() {
			last = client.LastSession.UTC().Format(time.RFC3339)
		}
		quiet = append(quiet, map[string]string{
			"user_id": client.UserID, "name": client.Name, "trainer_name": client.TrainerName, "last_session_at": last,
		})
	}
	return c.JSON(http.StatusOK, map[string]any{
		"week_start": week.Start, "totals": totalsJSON(week.Totals), "previous": totalsJSON(week.Previous),
		"trainers": trainers, "sessions": sessions, "clients_to_contact": quiet,
	})
}

func totalsJSON(totals reportuc.Totals) map[string]int {
	return map[string]int{
		"completed": totals.Completed, "cancelled": totals.Cancelled, "late_cancelled": totals.LateCancelled, "no_show": totals.NoShow,
	}
}
