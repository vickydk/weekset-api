package httpadapter

import (
	"context"
	"net/http"
	"time"

	"github.com/go-ozzo/ozzo-validation/v4"
	"github.com/labstack/echo/v4"

	"github.com/vickydk/weekset-api/internal/domain/membership"
	"github.com/vickydk/weekset-api/internal/domain/schedule"
	_ "github.com/vickydk/weekset-api/internal/platform/apierror" // the error body in the API docs
	"github.com/vickydk/weekset-api/internal/port"
)

// mountOutcomes adds how a session ends and the balance that counts it.
func (h bookingHandler) mountOutcomes(e *echo.Echo) {
	authed := e.Group("/v1", h.auth.requireUser)
	authed.GET("/session-policy", h.policy)
	authed.PUT("/session-policy", h.setPolicy)
	authed.GET("/bookings/:id/cancel-preview", h.cancelPreview)
	authed.POST("/bookings/:id/no-show", h.end(h.svc.NoShow))
	authed.POST("/bookings/:id/waive", h.end(h.svc.Waive))
	authed.GET("/balance", h.balance)
	authed.POST("/balance/entries/:id/report", h.reportEntry)
	authed.GET("/clients/:id/balance", h.balance)
	authed.POST("/clients/:id/balance/entries", h.addEntry)
	authed.PUT("/clients/:id/balance/valid-until", h.validUntil)
}

type policyBody struct {
	CutoffHours      *int  `json:"cancel_cutoff_hours" example:"12"`
	LateCancelCounts *bool `json:"late_cancel_counts" example:"true"`
	NoShowCounts     *bool `json:"no_show_counts" example:"true"`
}

func (b policyBody) Validate() error {
	return validation.ValidateStruct(&b,
		validation.Field(&b.CutoffHours, validation.NotNil),
		validation.Field(&b.LateCancelCounts, validation.NotNil),
		validation.Field(&b.NoShowCounts, validation.NotNil),
	)
}

func policyJSON(policy schedule.Policy) map[string]any {
	return map[string]any{
		"cancel_cutoff_hours": policy.CutoffHours, "late_cancel_counts": policy.LateCancelCounts, "no_show_counts": policy.NoShowCounts,
	}
}

// policy godoc
//
//	@Summary     The cancel rule
//	@Description Trainer only.
//	@Tags        Session rules
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Success     200 {object} map[string]any
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     403 {object} apierror.ErrorResponse "This role cannot do this"
//	@Router      /v1/session-policy [get]
func (h bookingHandler) policy(c echo.Context) error {
	policy, err := h.svc.Policy(c.Request().Context(), userID(c), requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	return c.JSON(http.StatusOK, policyJSON(policy))
}

// setPolicy godoc
//
//	@Summary     Change the cancel rule
//	@Description Trainer only. It counts for sessions booked from now on.
//	@Tags        Session rules
//	@Accept      json
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       body body policyBody true "body"
//	@Success     200 {object} map[string]any
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     403 {object} apierror.ErrorResponse "This role cannot do this"
//	@Router      /v1/session-policy [put]
func (h bookingHandler) setPolicy(c echo.Context) error {
	var body policyBody
	if err := decode(c, &body); err != nil {
		return nil
	}
	policy := schedule.Policy{CutoffHours: *body.CutoffHours, LateCancelCounts: *body.LateCancelCounts, NoShowCounts: *body.NoShowCounts}
	if err := h.svc.SetPolicy(c.Request().Context(), userID(c), policy, requestHeaders(c)); err != nil {
		return writeScheduleError(c, err)
	}
	return c.JSON(http.StatusOK, policyJSON(policy))
}

// cancelPreview godoc
//
//	@Summary     What a cancel does now
//	@Description Read before the confirmation. late and counts are the result if the person cancels at this moment.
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
//	@Router      /v1/bookings/{id}/cancel-preview [get]
func (h bookingHandler) cancelPreview(c echo.Context) error {
	preview, err := h.svc.PreviewCancel(c.Request().Context(), userID(c), c.Param("id"), requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	return c.JSON(http.StatusOK, map[string]any{
		"late": preview.Late, "counts": preview.Counts, "cancel_cutoff_hours": preview.Policy.CutoffHours,
	})
}

type endSession func(ctx context.Context, userID, bookingID string, headers membership.Headers) (port.Booking, error)

// end godoc
//
//	@Summary     One step in the life of a session
//	@Description coming is the client's answer to a reminder. no-show and waive are the trainer's. move/confirm and move/decline are the trainer's answer to a new hour, and DELETE move takes the request back. 409 has a code that says why.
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
//	@Router      /v1/bookings/{id}/coming [post]
//	@Router      /v1/bookings/{id}/no-show [post]
//	@Router      /v1/bookings/{id}/waive [post]
//	@Router      /v1/bookings/{id}/move/confirm [post]
//	@Router      /v1/bookings/{id}/move/decline [post]
//	@Router      /v1/bookings/{id}/move [delete]
func (h bookingHandler) end(call endSession) echo.HandlerFunc {
	return func(c echo.Context) error {
		booking, err := call(c.Request().Context(), userID(c), c.Param("id"), requestHeaders(c))
		if err != nil {
			return writeScheduleError(c, err)
		}
		return c.JSON(http.StatusOK, bookingJSON(booking))
	}
}

// balance godoc
//
//	@Summary     Sessions left
//	@Description A client reads their own. A trainer names a client. started is false until the trainer adds the first number.
//	@Tags        Balance
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       id path string true "id"
//	@Success     200 {object} map[string]any
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Router      /v1/balance [get]
//	@Router      /v1/clients/{id}/balance [get]
func (h bookingHandler) balance(c echo.Context) error {
	found, err := h.svc.ClientBalance(c.Request().Context(), userID(c), c.Param("id"), requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	return c.JSON(http.StatusOK, balanceJSON(found))
}

type entryBody struct {
	Reason string `json:"reason" example:"added"`
	Delta  int    `json:"delta" example:"10"`
	Note   string `json:"note" example:"Slow on the way down"`
}

func (b entryBody) Validate() error {
	return validation.ValidateStruct(&b, validation.Field(&b.Reason, validation.Required, validation.In("opening", "added", "correction")))
}

// addEntry godoc
//
//	@Summary     Add sessions or correct a mistake
//	@Description Trainer only. A correction needs a note.
//	@Tags        Balance
//	@Accept      json
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       id path string true "id"
//	@Param       body body entryBody true "body"
//	@Success     201 {object} map[string]any
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Failure     409 {object} apierror.ErrorResponse "Something changed meanwhile. Branch on error.code"
//	@Router      /v1/clients/{id}/balance/entries [post]
func (h bookingHandler) addEntry(c echo.Context) error {
	var body entryBody
	if err := decode(c, &body); err != nil {
		return nil
	}
	found, err := h.svc.AddBalance(c.Request().Context(), userID(c), c.Param("id"), body.Reason, body.Delta, body.Note, requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	return c.JSON(http.StatusCreated, balanceJSON(found))
}

type validUntilBody struct {
	ValidUntil string `json:"valid_until" example:"2027-03-31"`
}

func (b validUntilBody) Validate() error { return nil }

// validUntil godoc
//
//	@Summary     Set or clear the end date
//	@Description Trainer only. An empty date clears it.
//	@Tags        Balance
//	@Accept      json
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       id path string true "id"
//	@Param       body body validUntilBody true "body"
//	@Success     204
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Router      /v1/clients/{id}/balance/valid-until [put]
func (h bookingHandler) validUntil(c echo.Context) error {
	var body validUntilBody
	if err := decode(c, &body); err != nil {
		return nil
	}
	if err := h.svc.SetValidUntil(c.Request().Context(), userID(c), c.Param("id"), body.ValidUntil, requestHeaders(c)); err != nil {
		return writeScheduleError(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

type reportBody struct {
	Note string `json:"note" example:"I did not train that day"`
}

func (b reportBody) Validate() error { return nil }

// reportEntry godoc
//
//	@Summary     Report a wrong row
//	@Description Client only. Tells the trainer. note can stay empty, and the trainer reads it as client_note of that row.
//	@Tags        Balance
//	@Accept      json
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       id path string true "id"
//	@Param       body body reportBody true "body"
//	@Success     204
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     404 {object} apierror.ErrorResponse "It does not exist, or it is not the caller's"
//	@Router      /v1/balance/entries/{id}/report [post]
func (h bookingHandler) reportEntry(c echo.Context) error {
	var body reportBody
	if err := decode(c, &body); err != nil {
		return nil
	}
	if err := h.svc.ReportEntry(c.Request().Context(), userID(c), c.Param("id"), body.Note, requestHeaders(c)); err != nil {
		return writeScheduleError(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

func balanceJSON(found port.Balance) map[string]any {
	entries := make([]map[string]any, 0, len(found.Entries))
	for _, entry := range found.Entries {
		sessionAt := ""
		if !entry.SessionAt.IsZero() {
			sessionAt = entry.SessionAt.UTC().Format(time.RFC3339)
		}
		entries = append(entries, map[string]any{
			"id": entry.ID, "delta": entry.Delta, "reason": entry.Reason, "note": entry.Note, "client_note": entry.ClientNote, "left": entry.Left,
			"booking_id": entry.BookingID, "session_starts_at": sessionAt, "actor_name": entry.ActorName,
			"created_at": entry.CreatedAt.UTC().Format(time.RFC3339),
		})
	}
	return map[string]any{
		"started": found.Started, "left": found.Left, "valid_until": found.ValidUntil, "entries": entries,
	}
}
