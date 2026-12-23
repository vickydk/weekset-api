package httpadapter

import (
	"net/http"
	"regexp"
	"time"

	"github.com/go-ozzo/ozzo-validation/v4"
	"github.com/labstack/echo/v4"

	_ "github.com/vickydk/weekset-api/internal/platform/apierror" // the error body in the API docs
	"github.com/vickydk/weekset-api/internal/platform/logger"
	authuc "github.com/vickydk/weekset-api/internal/usecase/auth"
)

// A frame is one line of a Dart stack trace. Any other text could hold what a
// person typed, so it is refused.
var (
	crashFrame = regexp.MustCompile(`^(package|dart):[A-Za-z0-9_./-]+ \d+:\d+$`)
	crashType  = regexp.MustCompile(`^[A-Za-z0-9_<>, ?]+$`)
	crashBuild = regexp.MustCompile(`^[0-9A-Za-z.+-]{1,40}$`)
)

type crashBody struct {
	Type     string   `json:"type" example:"StateError"`
	Frames   []string `json:"frames" example:"package:weekset/app.dart 12:3"`
	Version  string   `json:"version" example:"1.0.0+1"`
	Platform string   `json:"platform" example:"ios"`
}

func (b crashBody) Validate() error {
	return validation.ValidateStruct(&b,
		validation.Field(&b.Type, validation.Required, validation.Length(1, 80), validation.Match(crashType)),
		validation.Field(&b.Frames, validation.Length(0, 30), validation.Each(validation.Length(1, 160), validation.Match(crashFrame))),
		validation.Field(&b.Version, validation.Required, validation.Match(crashBuild)),
		validation.Field(&b.Platform, validation.Required, validation.In("ios", "android")),
	)
}

// MountCrashes adds the route that takes a crash of the app.
func MountCrashes(e *echo.Echo, auth *authuc.Service) {
	limit := newLimiter(10, time.Minute)
	e.POST("/v1/crash-reports", reportCrash, limit.middleware, authHandler{svc: auth}.requireUser)
}

// reportCrash godoc
//
//	@Summary     Record a crash
//	@Description Send the type of the error and where it happened, never its message. The log keeps no person with it.
//	@Tags        App
//	@Accept      json
//	@Produce     json
//	@Security    BearerAuth
//	@Param       body body crashBody true "body"
//	@Success     204
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Failure     429 {object} apierror.ErrorResponse "Wait a minute"
//	@Router      /v1/crash-reports [post]
func reportCrash(c echo.Context) error {
	var body crashBody
	if err := decode(c, &body); err != nil {
		return nil
	}
	logger.Get().Error(c.Request().Context(), "app crashed",
		logger.Field{Key: "type", Val: body.Type}, logger.Field{Key: "frames", Val: body.Frames},
		logger.Field{Key: "version", Val: body.Version}, logger.Field{Key: "platform", Val: body.Platform})
	return c.NoContent(http.StatusNoContent)
}
