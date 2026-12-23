package httpadapter

import (
	"context"
	"net/http"
	"time"

	"github.com/labstack/echo/v4"

	"github.com/vickydk/weekset-api/internal/platform/apierror"
	"github.com/vickydk/weekset-api/internal/platform/logger"
)

// StatusResponse is the body of the probe routes.
type StatusResponse struct {
	Status string `json:"status" example:"ok"`
} // @name StatusResponse

// Health godoc
//
//	@Summary     Liveness
//	@Description Process is up. The Flutter app does not call this. Use it for probes.
//	@Tags        Health
//	@Produce     json
//	@Success     200 {object} StatusResponse
//	@Router      /health [get]
func Health(c echo.Context) error {
	apierror.WriteJSON(c.Response(), http.StatusOK, StatusResponse{Status: "ok"})
	return nil
}

// Ping checks one dependency.
type Ping func(ctx context.Context) error

// Ready godoc
//
//	@Summary     Readiness
//	@Description The process can serve and the database answers. The Flutter app does not call this.
//	@Tags        Health
//	@Produce     json
//	@Success     200 {object} StatusResponse
//	@Failure     503 {object} apierror.ErrorResponse
//	@Router      /ready [get]
func Ready(ping Ping) echo.HandlerFunc {
	return func(c echo.Context) error {
		if ping != nil {
			ctx, cancel := context.WithTimeout(c.Request().Context(), 2*time.Second)
			defer cancel()
			if err := ping(ctx); err != nil {
				logger.Get().Error(ctx, "not ready", logger.Field{Key: "error", Val: err})
				apierror.Write(c.Response(), http.StatusServiceUnavailable, "unavailable", "not ready")
				return nil
			}
		}
		apierror.WriteJSON(c.Response(), http.StatusOK, StatusResponse{Status: "ok"})
		return nil
	}
}
