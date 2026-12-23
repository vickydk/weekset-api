package httpadapter

import (
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/go-ozzo/ozzo-validation/v4"
	"github.com/labstack/echo/v4"

	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/platform/apierror"
	"github.com/vickydk/weekset-api/internal/platform/logger"
	authuc "github.com/vickydk/weekset-api/internal/usecase/auth"
)

type authHandler struct {
	svc *authuc.Service
}

type signupBody struct {
	DisplayName string `json:"display_name" example:"Maya"`
	AccountType string `json:"account_type" example:"client"`
}

func (b signupBody) Validate() error {
	return validation.ValidateStruct(&b,
		validation.Field(&b.DisplayName, validation.Required, validation.RuneLength(1, 80), validation.By(notBlank)),
		validation.Field(&b.AccountType, validation.Required, validation.In("client", "trainer", "manager")),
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

// MountAuth adds the two sign-in routes and the signed-in /v1/me routes.
func MountAuth(e *echo.Echo, svc *authuc.Service) {
	h := authHandler{svc: svc}
	limit := newLimiter(10, time.Minute)
	v1 := e.Group("/v1")
	// The app logs in at every start, and a whole gym shares one address.
	v1.POST("/auth/login", h.login, newLimiter(120, time.Minute).middleware)
	v1.POST("/auth/signup", h.signup, limit.middleware)
	authed := v1.Group("", h.requireUser)
	authed.GET("/me", h.me)
	authed.PATCH("/me", h.rename)
	authed.POST("/me/deletion-request", h.requestDeletion)
}

// login godoc
//
//	@Summary     Open the account of a signed-in person
//	@Description Call after every Firebase sign-in, with the ID token from getIdToken() in the Authorization header. On 404 `no_account` the person is new: let them choose a role, then call signup, trainer-workspaces or fitness-centers. Every other route takes the same header. Firebase renews the token, so read it again before each request.
//	@Tags        Account
//	@Produce     json
//	@Security    BearerAuth
//	@Success     200 {object} meResponse
//	@Failure     401 {object} apierror.ErrorResponse "The Firebase token is missing, expired or false"
//	@Failure     404 {object} apierror.ErrorResponse "no_account: signed in, but without a Weekset account"
//	@Failure     429 {object} apierror.ErrorResponse "Too many tries. Wait a minute"
//	@Failure     503 {object} apierror.ErrorResponse "The token could not be checked. Keep the person signed in and try again"
//	@Router      /v1/auth/login [post]
func (h authHandler) login(c echo.Context) error {
	profile, err := h.svc.Login(c.Request().Context(), bearer(c))
	if err != nil {
		return writeUseError(c, err)
	}
	return c.JSON(http.StatusOK, profileJSON(profile))
}

// signup godoc
//
//	@Summary     Create a Weekset account for a signed-in person
//	@Description Call once, after login answered 404. The email comes from the Firebase token. The account type is a label and opens no menu: a client or a trainer waits for an invite. A trainer who starts alone uses /v1/trainer-workspaces instead.
//	@Tags        Account
//	@Accept      json
//	@Produce     json
//	@Security    BearerAuth
//	@Param       body body signupBody true "body"
//	@Success     201 {object} meResponse
//	@Failure     400 {object} apierror.ErrorResponse "The body is not valid, or email_needed: the sign-in shares no email"
//	@Failure     401 {object} apierror.ErrorResponse "The Firebase token is missing, expired or false"
//	@Failure     409 {object} apierror.ErrorResponse "already_registered: call login. email_in_use: another account has this email"
//	@Failure     429 {object} apierror.ErrorResponse "Too many tries. Wait a minute"
//	@Failure     503 {object} apierror.ErrorResponse "The token could not be checked. Try again"
//	@Router      /v1/auth/signup [post]
func (h authHandler) signup(c echo.Context) error {
	var body signupBody
	if err := decode(c, &body); err != nil {
		return nil
	}
	profile, err := h.svc.Signup(c.Request().Context(), authuc.SignupInput{
		IDToken: bearer(c), DisplayName: body.DisplayName, AccountType: user.AccountType(body.AccountType),
	})
	if err != nil {
		return writeUseError(c, err)
	}
	return c.JSON(http.StatusCreated, profileJSON(profile))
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
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Router      /v1/me [get]
func (h authHandler) me(c echo.Context) error {
	profile, err := h.svc.Me(c.Request().Context(), userID(c))
	if err != nil {
		return writeUseError(c, err)
	}
	return c.JSON(http.StatusOK, profileJSON(profile))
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
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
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
//	@Failure     401 {object} apierror.ErrorResponse "Get a new Firebase ID token, then try once more"
//	@Router      /v1/me/deletion-request [post]
func (h authHandler) requestDeletion(c echo.Context) error {
	if err := h.svc.RequestDeletion(c.Request().Context(), userID(c)); err != nil {
		return writeUseError(c, err)
	}
	return c.NoContent(http.StatusNoContent)
}

func (h authHandler) requireUser(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		id, err := h.svc.Subject(c.Request().Context(), bearer(c))
		if err != nil {
			return writeUseError(c, err)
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
	case errors.Is(err, user.ErrNoAccount):
		apierror.Write(c.Response(), http.StatusNotFound, "no_account", user.ErrNoAccount.Error())
	case errors.Is(err, user.ErrAlreadyRegistered):
		apierror.Write(c.Response(), http.StatusConflict, "already_registered", user.ErrAlreadyRegistered.Error())
	case errors.Is(err, user.ErrNoEmail):
		apierror.Write(c.Response(), http.StatusBadRequest, "email_needed", user.ErrNoEmail.Error())
	case errors.Is(err, user.ErrSignInUnavailable):
		apierror.Write(c.Response(), http.StatusServiceUnavailable, "sign_in_unavailable", user.ErrSignInUnavailable.Error())
	case errors.Is(err, user.ErrEmailInUse):
		apierror.Write(c.Response(), http.StatusConflict, "email_in_use", user.ErrEmailInUse.Error())
	default:
		logger.Get().Error(c.Request().Context(), "auth failed", logger.Field{Key: "error", Val: err})
		apierror.Write(c.Response(), http.StatusInternalServerError, "internal_error", "unexpected error")
	}
	return nil
}

// bearer is the Firebase ID token of the request, or nothing.
func bearer(c echo.Context) string {
	scheme, token, ok := strings.Cut(c.Request().Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") {
		return ""
	}
	return strings.TrimSpace(token)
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
