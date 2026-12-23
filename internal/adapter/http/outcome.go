package httpadapter

import (
	"context"
	"net/http"
	"time"

	"github.com/go-ozzo/ozzo-validation/v4"
	"github.com/labstack/echo/v4"

	"github.com/vickydk/weekset-api/internal/domain/membership"
	"github.com/vickydk/weekset-api/internal/domain/schedule"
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
	CutoffHours      *int  `json:"cancel_cutoff_hours"`
	LateCancelCounts *bool `json:"late_cancel_counts"`
	NoShowCounts     *bool `json:"no_show_counts"`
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

func (h bookingHandler) policy(c echo.Context) error {
	policy, err := h.svc.Policy(c.Request().Context(), userID(c), requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	return c.JSON(http.StatusOK, policyJSON(policy))
}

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

func (h bookingHandler) end(call endSession) echo.HandlerFunc {
	return func(c echo.Context) error {
		booking, err := call(c.Request().Context(), userID(c), c.Param("id"), requestHeaders(c))
		if err != nil {
			return writeScheduleError(c, err)
		}
		return c.JSON(http.StatusOK, bookingJSON(booking))
	}
}

func (h bookingHandler) balance(c echo.Context) error {
	found, err := h.svc.ClientBalance(c.Request().Context(), userID(c), c.Param("id"), requestHeaders(c))
	if err != nil {
		return writeScheduleError(c, err)
	}
	return c.JSON(http.StatusOK, balanceJSON(found))
}

type entryBody struct {
	Reason string `json:"reason"`
	Delta  int    `json:"delta"`
	Note   string `json:"note"`
}

func (b entryBody) Validate() error {
	return validation.ValidateStruct(&b, validation.Field(&b.Reason, validation.Required, validation.In("opening", "added", "correction")))
}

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
	ValidUntil string `json:"valid_until"`
}

func (b validUntilBody) Validate() error { return nil }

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

func (h bookingHandler) reportEntry(c echo.Context) error {
	if err := h.svc.ReportEntry(c.Request().Context(), userID(c), c.Param("id"), requestHeaders(c)); err != nil {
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
			"id": entry.ID, "delta": entry.Delta, "reason": entry.Reason, "note": entry.Note, "left": entry.Left,
			"booking_id": entry.BookingID, "session_starts_at": sessionAt, "actor_name": entry.ActorName,
			"created_at": entry.CreatedAt.UTC().Format(time.RFC3339),
		})
	}
	return map[string]any{
		"started": found.Started, "left": found.Left, "valid_until": found.ValidUntil, "entries": entries,
	}
}
