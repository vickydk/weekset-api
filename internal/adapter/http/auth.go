package httpadapter

import (
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-ozzo/ozzo-validation/v4"
	"github.com/go-ozzo/ozzo-validation/v4/is"
	"github.com/labstack/echo/v4"

	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/platform/apierror"
	"github.com/vickydk/weekset-api/internal/platform/logger"
	authuc "github.com/vickydk/weekset-api/internal/usecase/auth"
)

type authHandler struct {
	svc *authuc.Service
}

type registerBody struct {
	Email       string `json:"email" example:"maya@example.com"`
	Password    string `json:"password" example:"a long password"`
	DisplayName string `json:"display_name" example:"Maya"`
	AccountType string `json:"account_type" example:"client"`
}

func (b registerBody) Validate() error {
	return validation.ValidateStruct(&b,
		validation.Field(&b.Email, validation.Required, is.EmailFormat),
		validation.Field(&b.Password, validation.Required, validation.Length(8, 128)),
		validation.Field(&b.DisplayName, validation.Required, validation.Length(1, 80)),
		validation.Field(&b.AccountType, validation.Required, validation.In("client", "trainer", "manager")),
	)
}

type loginBody struct {
	Email    string `json:"email" example:"maya@example.com"`
	Password string `json:"password" example:"a long password"`
}

func (b loginBody) Validate() error {
	return validation.ValidateStruct(&b,
		validation.Field(&b.Email, validation.Required, is.EmailFormat),
		validation.Field(&b.Password, validation.Required),
	)
}

type refreshBody struct {
	RefreshToken string `json:"refresh_token" example:"opaque"`
}

func (b refreshBody) Validate() error {
	return validation.ValidateStruct(&b,
		validation.Field(&b.RefreshToken, validation.Required),
	)
}

type passwordBody struct {
	CurrentPassword string `json:"current_password" example:"a long password"`
	NewPassword     string `json:"new_password" example:"another long password"`
}

func (b passwordBody) Validate() error {
	return validation.ValidateStruct(&b,
		validation.Field(&b.CurrentPassword, validation.Required),
		validation.Field(&b.NewPassword, validation.Required, validation.Length(8, 128)),
	)
}

type displayNameBody struct {
	DisplayName string `json:"display_name" example:"Maya"`
}

func (b displayNameBody) Validate() error {
	return validation.ValidateStruct(&b, validation.Field(&b.DisplayName, validation.Required, validation.RuneLength(1, 80), validation.By(notBlank)))
}

func notBlank(value any) error {
	if name, ok := value.(string); ok && strings.TrimSpace(name) == "" {
		return errors.New("cannot be blank")
	}
	return nil
}

type resetBody struct {
	Token    string `json:"token" example:"opaque"`
	Password string `json:"password" example:"a long password"`
}

func (b resetBody) Validate() error {
	return validation.ValidateStruct(&b,
		validation.Field(&b.Token, validation.Required),
		validation.Field(&b.Password, validation.Required, validation.Length(8, 128)),
	)
}

type emailBody struct {
	Email string `json:"email" example:"maya@example.com"`
}

func (b emailBody) Validate() error {
	return validation.ValidateStruct(&b,
		validation.Field(&b.Email, validation.Required, is.EmailFormat),
	)
}

// MountAuth adds the public auth routes and the signed-in /v1/me routes.
func MountAuth(e *echo.Echo, svc *authuc.Service) {
	h := authHandler{svc: svc}
	limit := newLimiter(10, time.Minute)
	v1 := e.Group("/v1")
	v1.POST("/auth/register", h.register, limit.middleware)
	v1.POST("/auth/login", h.login, limit.middleware)
	v1.POST("/auth/refresh", h.refresh)
	v1.POST("/auth/logout", h.logout)
	v1.POST("/auth/password/forgot", h.forgot, limit.middleware)
	v1.POST("/auth/password/reset", h.reset)
	authed := v1.Group("", h.requireUser)
	authed.GET("/me", h.me)
	authed.PATCH("/me", h.rename)
	authed.POST("/me/password", h.changePassword)
	authed.POST("/me/deletion-request", h.requestDeletion)
}

// register godoc
//
//	@Summary     Register a client, trainer or manager
//	@Description Creates the account without a membership. Keep both tokens in secure storage. The role comes from a membership, never from this body.
//	@Tags        Auth
//	@Accept      json
//	@Produce     json
//	@Param       body body registerBody true "body"
//	@Success     201 {object} sessionResponse
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     409 {object} apierror.ErrorResponse "Something changed meanwhile. Branch on error.code"
//	@Failure     429 {object} apierror.ErrorResponse "Too many tries. Wait a minute"
//	@Router      /v1/auth/register [post]
func (h authHandler) register(c echo.Context) error {
	var body registerBody
	if err := decode(c, &body); err != nil {
		return nil
	}
	session, err := h.svc.Register(c.Request().Context(), authuc.RegisterInput{
		Email:       body.Email,
		Password:    body.Password,
		DisplayName: body.DisplayName,
		AccountType: user.AccountType(body.AccountType),
	})
	if err != nil {
		return writeUseError(c, err)
	}
	return c.JSON(http.StatusCreated, sessionJSON(session))
}

// login godoc
//
//	@Summary     Sign in
//	@Description A wrong email and a wrong password give the same 401. Keep both tokens in secure storage.
//	@Tags        Auth
//	@Accept      json
//	@Produce     json
//	@Param       body body loginBody true "body"
//	@Success     200 {object} sessionResponse
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Renew the session, then try once more"
//	@Failure     429 {object} apierror.ErrorResponse "Too many tries. Wait a minute"
//	@Router      /v1/auth/login [post]
func (h authHandler) login(c echo.Context) error {
	var body loginBody
	if err := decode(c, &body); err != nil {
		return nil
	}
	session, err := h.svc.Login(c.Request().Context(), body.Email, body.Password)
	if err != nil {
		return writeUseError(c, err)
	}
	return c.JSON(http.StatusOK, sessionJSON(session))
}

// refresh godoc
//
//	@Summary     Renew the session
//	@Description Call once when a request answers 401. Replace both tokens. On 401 here, sign out. A token works once, so share one renewal between requests.
//	@Tags        Auth
//	@Accept      json
//	@Produce     json
//	@Param       body body refreshBody true "body"
//	@Success     200 {object} sessionResponse
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Renew the session, then try once more"
//	@Router      /v1/auth/refresh [post]
func (h authHandler) refresh(c echo.Context) error {
	var body refreshBody
	if err := decode(c, &body); err != nil {
		return nil
	}
	session, err := h.svc.Refresh(c.Request().Context(), body.RefreshToken)
	if err != nil {
		return writeUseError(c, err)
	}
	return c.JSON(http.StatusOK, sessionJSON(session))
}

// logout godoc
//
//	@Summary     Sign out
//	@Description Remove the phone with DELETE /v1/devices/{id} first. Then delete the stored tokens, whatever this answers.
//	@Tags        Auth
//	@Accept      json
//	@Produce     json
//	@Param       body body refreshBody true "body"
//	@Success     204
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Router      /v1/auth/logout [post]
func (h authHandler) logout(c echo.Context) error {
	var body refreshBody
	if err := c.Bind(&body); err != nil {
		apierror.Write(c.Response(), http.StatusBadRequest, "invalid_request", "invalid request body")
		return nil
	}
	if err := h.svc.Logout(c.Request().Context(), body.RefreshToken); err != nil {
		return writeUseError(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

// forgot godoc
//
//	@Summary     Ask for a reset email
//	@Description Always answers 204, so it does not tell whether the account exists.
//	@Tags        Auth
//	@Accept      json
//	@Produce     json
//	@Param       body body emailBody true "body"
//	@Success     204
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     429 {object} apierror.ErrorResponse "Too many tries. Wait a minute"
//	@Router      /v1/auth/password/forgot [post]
func (h authHandler) forgot(c echo.Context) error {
	var body emailBody
	if err := decode(c, &body); err != nil {
		return nil
	}
	if err := h.svc.Forgot(c.Request().Context(), body.Email); err != nil {
		return writeUseError(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

// reset godoc
//
//	@Summary     Choose a new password with the emailed code
//	@Description The code works once, for 24 hours. The error code is reset_invalid when it does not. Every phone is signed out.
//	@Tags        Auth
//	@Accept      json
//	@Produce     json
//	@Param       body body resetBody true "body"
//	@Success     204
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Router      /v1/auth/password/reset [post]
func (h authHandler) reset(c echo.Context) error {
	var body resetBody
	if err := decode(c, &body); err != nil {
		return nil
	}
	if err := h.svc.ResetPassword(c.Request().Context(), body.Token, body.Password); err != nil {
		return writeUseError(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

// me godoc
//
//	@Summary     The signed-in person
//	@Description Call at start to learn the memberships. An empty list opens the locked screen.
//	@Tags        Account
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Success     200 {object} meResponse
//	@Failure     401 {object} apierror.ErrorResponse "Renew the session, then try once more"
//	@Router      /v1/me [get]
func (h authHandler) me(c echo.Context) error {
	profile, err := h.svc.Me(c.Request().Context(), userID(c))
	if err != nil {
		return writeUseError(c, err)
	}
	return c.JSON(http.StatusOK, profileJSON(profile))
}

// changePassword godoc
//
//	@Summary     Change the password
//	@Description Every phone is signed out, so sign in again. The code wrong_password means the current password does not match.
//	@Tags        Account
//	@Accept      json
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Param       body body passwordBody true "body"
//	@Success     204
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Renew the session, then try once more"
//	@Router      /v1/me/password [post]
func (h authHandler) changePassword(c echo.Context) error {
	var body passwordBody
	if err := decode(c, &body); err != nil {
		return nil
	}
	err := h.svc.ChangePassword(c.Request().Context(), userID(c), body.CurrentPassword, body.NewPassword)
	if errors.Is(err, user.ErrUnauthorized) {
		// Not 401: the session is fine, and a client would renew it and try again.
		apierror.Write(c.Response(), http.StatusBadRequest, "wrong_password", "the current password is not right")
		return nil
	}
	if err != nil {
		return writeUseError(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

// rename godoc
//
//	@Summary     Change your own name
//	@Description The email stays as it was registered. Read GET /v1/me again afterwards.
//	@Tags        Account
//	@Accept      json
//	@Produce     json
//	@Security    BearerAuth
//	@Param       body body displayNameBody true "body"
//	@Success     204
//	@Failure     400 {object} apierror.ErrorResponse "The body or a parameter is not valid"
//	@Failure     401 {object} apierror.ErrorResponse "Renew the session, then try once more"
//	@Router      /v1/me [patch]
func (h authHandler) rename(c echo.Context) error {
	var body displayNameBody
	if err := decode(c, &body); err != nil {
		return nil
	}
	if err := h.svc.Rename(c.Request().Context(), userID(c), body.DisplayName); err != nil {
		return writeUseError(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

// requestDeletion godoc
//
//	@Summary     Ask to delete the account
//	@Description For every kind of account. A second request changes nothing. Show Request sent, without a promised number of days.
//	@Tags        Account
//	@Produce     json
//	@Security    BearerAuth
//	@Param       X-Weekset-Center header string false "The selected center, for a person with more than one"
//	@Param       X-Weekset-Branch header string false "The selected branch, for a manager or the center account"
//	@Success     204
//	@Failure     401 {object} apierror.ErrorResponse "Renew the session, then try once more"
//	@Router      /v1/me/deletion-request [post]
func (h authHandler) requestDeletion(c echo.Context) error {
	if err := h.svc.RequestDeletion(c.Request().Context(), userID(c)); err != nil {
		return writeUseError(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

func (h authHandler) requireUser(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		header := c.Request().Header.Get("Authorization")
		raw, ok := cutBearer(header)
		if !ok || raw == "" {
			apierror.Write(c.Response(), http.StatusUnauthorized, "unauthorized", "unauthorized")
			return nil
		}
		id, err := h.svc.Subject(raw)
		if err != nil {
			apierror.Write(c.Response(), http.StatusUnauthorized, "unauthorized", "unauthorized")
			return nil
		}
		c.Set("userID", id)
		return next(c)
	}
}

func userID(c echo.Context) string {
	id, _ := c.Get("userID").(string)
	return id
}

func decode(c echo.Context, dest interface{ Validate() error }) error {
	if err := c.Bind(dest); err != nil {
		apierror.Write(c.Response(), http.StatusBadRequest, "invalid_request", "invalid request body")
		return err
	}
	if err := dest.Validate(); err != nil {
		apierror.Write(c.Response(), http.StatusBadRequest, "validation_error", err.Error())
		return err
	}
	return nil
}

func writeUseError(c echo.Context, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, user.ErrUnauthorized):
		apierror.Write(c.Response(), http.StatusUnauthorized, "unauthorized", "unauthorized")
	case errors.Is(err, user.ErrEmailInUse):
		apierror.Write(c.Response(), http.StatusConflict, "email_in_use", user.ErrEmailInUse.Error())
	case errors.Is(err, user.ErrResetInvalid):
		apierror.Write(c.Response(), http.StatusBadRequest, "reset_invalid", user.ErrResetInvalid.Error())
	default:
		logger.Get().Error(c.Request().Context(), "auth failed", logger.Field{Key: "error", Val: err})
		apierror.Write(c.Response(), http.StatusInternalServerError, "internal_error", "unexpected error")
	}
	return nil
}

func cutBearer(header string) (string, bool) {
	const prefix = "Bearer "
	if len(header) <= len(prefix) || header[:len(prefix)] != prefix {
		return "", false
	}
	return header[len(prefix):], true
}

type sessionResponse struct {
	AccessToken  string          `json:"access_token" example:"jwt"`
	RefreshToken string          `json:"refresh_token" example:"opaque"`
	ExpiresIn    int             `json:"expires_in" example:"900"`
	ID           string          `json:"id" example:"00000000-0000-4000-8000-0000000000c1"`
	Email        string          `json:"email" example:"maya@example.com"`
	DisplayName  string          `json:"display_name" example:"Maya"`
	AccountType  string          `json:"account_type" example:"client"`
	Memberships  []membershipDTO `json:"memberships"`
}

type membershipDTO struct {
	Role            string      `json:"role" example:"client"`
	Status          string      `json:"status" example:"active"`
	FitnessCenterID string      `json:"fitness_center_id" example:"00000000-0000-4000-8000-0000000000a1"`
	CenterName      string      `json:"center_name" example:"Harbor"`
	BranchID        *string     `json:"branch_id" example:"00000000-0000-4000-8000-0000000000b1"`
	BranchName      *string     `json:"branch_name" example:"Downtown"`
	Branches        []branchDTO `json:"branches"`
	TrainerUserID   *string     `json:"trainer_user_id" example:"00000000-0000-4000-8000-0000000000d1"`
}

type branchDTO struct {
	ID   string `json:"id" example:"00000000-0000-4000-8000-0000000000c1"`
	Name string `json:"name" example:"Squat"`
}

func sessionJSON(session authuc.Session) sessionResponse {
	return sessionResponse{
		AccessToken:  session.AccessToken,
		RefreshToken: session.RefreshToken,
		ExpiresIn:    session.ExpiresIn,
		ID:           session.Profile.ID,
		Email:        session.Profile.Email,
		DisplayName:  session.Profile.DisplayName,
		AccountType:  string(session.Profile.AccountType),
		Memberships:  membershipsJSON(session.Profile),
	}
}

func profileJSON(profile authuc.Profile) meResponse {
	return meResponse{
		ID:          profile.ID,
		Email:       profile.Email,
		DisplayName: profile.DisplayName,
		AccountType: string(profile.AccountType),
		Memberships: membershipsJSON(profile),
	}
}

type meResponse struct {
	ID          string          `json:"id" example:"00000000-0000-4000-8000-0000000000c1"`
	Email       string          `json:"email" example:"maya@example.com"`
	DisplayName string          `json:"display_name" example:"Maya"`
	AccountType string          `json:"account_type" example:"client"`
	Memberships []membershipDTO `json:"memberships"`
}

func membershipsJSON(profile authuc.Profile) []membershipDTO {
	if profile.Memberships == nil {
		return []membershipDTO{}
	}
	out := make([]membershipDTO, 0, len(profile.Memberships))
	for _, row := range profile.Memberships {
		item := membershipDTO{
			Role:            row.Role,
			Status:          row.Status,
			FitnessCenterID: row.FitnessCenterID,
			CenterName:      row.CenterName,
			Branches:        []branchDTO{},
		}
		if row.BranchID != "" {
			item.BranchID = &row.BranchID
			item.BranchName = &row.BranchName
		}
		if row.TrainerUserID != "" {
			item.TrainerUserID = &row.TrainerUserID
		}
		for _, branch := range row.Branches {
			item.Branches = append(item.Branches, branchDTO{ID: branch.ID, Name: branch.Name})
		}
		out = append(out, item)
	}
	return out
}

type limiter struct {
	mu     sync.Mutex
	limit  int
	window time.Duration
	hits   map[string][]time.Time
}

func newLimiter(limit int, window time.Duration) *limiter {
	return &limiter{limit: limit, window: window, hits: map[string][]time.Time{}}
}

func (l *limiter) middleware(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		key := clientIP(c) + " " + c.Path()
		now := time.Now()
		l.mu.Lock()
		var recent []time.Time
		for _, at := range l.hits[key] {
			if now.Sub(at) < l.window {
				recent = append(recent, at)
			}
		}
		if len(recent) >= l.limit {
			l.hits[key] = recent
			l.mu.Unlock()
			apierror.Write(c.Response(), http.StatusTooManyRequests, "rate_limited", "rate_limited")
			return nil
		}
		l.hits[key] = append(recent, now)
		l.mu.Unlock()
		return next(c)
	}
}

func clientIP(c echo.Context) string {
	host, _, err := net.SplitHostPort(c.Request().RemoteAddr)
	if err != nil {
		return c.RealIP()
	}
	if host == "" {
		return c.RealIP()
	}
	return host
}
