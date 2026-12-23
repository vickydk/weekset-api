package httpadapter

import (
	"net/http"
	"time"

	"github.com/labstack/echo/v4"

	_ "github.com/vickydk/weekset-api/internal/platform/apierror" // the error body in the API docs
	authuc "github.com/vickydk/weekset-api/internal/usecase/auth"
	homeuc "github.com/vickydk/weekset-api/internal/usecase/home"
)

// MountHome adds the role dashboard.
func MountHome(e *echo.Echo, svc *homeuc.Service, authSvc *authuc.Service) {
	h := homeHandler{svc: svc, auth: authHandler{svc: authSvc}}
	e.GET("/v1/home", h.home, h.auth.requireUser)
}

type homeHandler struct {
	svc  *homeuc.Service
	auth authHandler
}

// home godoc
//
//	@Summary     The first tab
//	@Description Choose the words from question_code, empty_code, action_code and the attention code. The English texts stay for older apps.
//	@Tags        Home
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Success     200 {object} map[string]any
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     403 {object} apierror.ErrorResponse "This role cannot do this"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Router      /v1/home [get]
func (h homeHandler) home(c echo.Context) error {
	card, err := h.svc.Home(c.Request().Context(), userID(c), requestHeaders(c))
	if err != nil {
		return writeCenterError(c, err)
	}
	body := map[string]any{
		"role":           card.Role,
		"question":       card.Question,
		"center_name":    card.CenterName,
		"branch_name":    card.BranchName,
		"empty_title":    card.EmptyTitle,
		"empty_message":  card.EmptyMessage,
		"primary_action": card.PrimaryAction,
		"question_code":  card.QuestionCode,
		"empty_code":     card.EmptyCode,
		"action_code":    card.ActionCode,
		"attention":      attentionJSON(card.Attention),
		"sessions":       timetableJSON(card.Sessions),
		"branches":       branchJSON(card.Branches),
	}
	if card.Requests != nil {
		body["requests"] = requestJSON(card.Requests)
	}
	if card.Solo != nil {
		body["solo"] = map[string]any{"count": card.Solo.Count, "first": card.Solo.First, "plan_id": card.Solo.PlanID, "logged": card.Solo.Logged, "finished": card.Solo.Finished}
	}
	return c.JSON(http.StatusOK, body)
}

func attentionJSON(rows []homeuc.Attention) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, map[string]any{"label": row.Label, "action": row.Action, "code": row.Code, "params": row.Params})
	}
	return out
}

func timetableJSON(rows []homeuc.Session) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		movesTo := ""
		if !row.MovesTo.IsZero() {
			movesTo = row.MovesTo.UTC().Format(time.RFC3339)
		}
		out = append(out, map[string]any{
			"cover": row.Cover, "moves_to": movesTo,
			"id": row.ID, "time": row.Time, "starts_at": row.StartsAt.UTC().Format(time.RFC3339), "client_name": row.ClientName, "trainer_name": row.TrainerName,
			"branch_name": row.BranchName, "status": row.Status, "has_log": row.HasLog, "coming": row.Coming,
			"cancelled_by_trainer": row.ByTrainer, "counts_session": row.Counts,
		})
	}
	return out
}

func requestJSON(rows []homeuc.Request) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		dates := make([]map[string]string, 0, len(row.Dates))
		for _, date := range row.Dates {
			dates = append(dates, dateJSON(date))
		}
		item := map[string]any{
			"id": row.BookingID, "series_id": row.SeriesID, "client_name": row.ClientName, "dates": dates, "kind": "session",
		}
		switch {
		case row.Move:
			item["kind"], item["from"], item["expires_at"] = "move", dateJSON(row.From), row.Expires.UTC().Format(time.RFC3339)
		case row.SeriesID != "":
			item["kind"] = "series"
		}
		out = append(out, item)
	}
	return out
}

func dateJSON(date homeuc.RequestDate) map[string]string {
	return map[string]string{"starts_at": date.StartsAt.UTC().Format(time.RFC3339), "day": date.Day, "time": date.Time}
}

func branchJSON(rows []homeuc.BranchLoad) []map[string]any {
	out := make([]map[string]any, 0, len(rows))
	for _, row := range rows {
		out = append(out, map[string]any{
			"name": row.Name, "sessions_today": row.SessionsToday,
			"has_manager": row.HasManager, "requests_waiting": row.RequestsWaiting, "clients_without_pt": row.ClientsWithoutPT,
		})
	}
	return out
}
