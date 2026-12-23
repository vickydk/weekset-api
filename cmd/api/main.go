// Weekset API. This process serves health probes until the feature
// modules are wired.
package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"time"

	httpadapter "github.com/vickydk/weekset-api/internal/adapter/http"
	"github.com/vickydk/weekset-api/internal/adapter/postgres"
	"github.com/vickydk/weekset-api/internal/platform/logger"
	"github.com/vickydk/weekset-api/internal/platform/password"
	"github.com/vickydk/weekset-api/internal/platform/token"
	authuc "github.com/vickydk/weekset-api/internal/usecase/auth"
	centeruc "github.com/vickydk/weekset-api/internal/usecase/center"
	homeuc "github.com/vickydk/weekset-api/internal/usecase/home"
	peopleuc "github.com/vickydk/weekset-api/internal/usecase/people"
	scheduleuc "github.com/vickydk/weekset-api/internal/usecase/schedule"
)

func main() {
	port := os.Getenv("APP_PORT")
	if port == "" {
		port = "8080"
	}

	var ping httpadapter.Ping
	var store *postgres.Store
	if databaseURL := os.Getenv("DATABASE_URL"); databaseURL != "" {
		var err error
		store, err = postgres.NewStore(context.Background(), databaseURL)
		if err != nil {
			logger.Get().Error(context.Background(), "database", logger.Field{Key: "error", Val: err})
			os.Exit(1)
		}
		defer store.Close()
		ping = store.Ping
	}
	router := httpadapter.NewRouter(ping)
	if store != nil {
		secret, err := token.Secret(os.Getenv("APP_ENV"), os.Getenv("JWT_SECRET"))
		if err != nil {
			logger.Get().Error(context.Background(), "configuration", logger.Field{Key: "error", Val: err})
			os.Exit(1)
		}
		authSvc := &authuc.Service{
			Users:  store,
			Tokens: store,
			Resets: store,
			Mailer: postgres.LogMailer{},
			Hasher: password.Default(),
			Issuer: token.Issuer{Secret: []byte(secret), TTL: 15 * time.Minute},
		}
		httpadapter.MountAuth(router, authSvc)
		peopleSvc := &peopleuc.Service{Centers: store, Users: store, Workspaces: store}
		centerSvc := &centeruc.Service{
			Centers:    store,
			Workspaces: store,
			Users:      store,
			Auth:       authSvc,
			Hasher:     password.Default(),
		}
		httpadapter.MountCenter(router, centerSvc, peopleSvc, authSvc)
		httpadapter.MountWorkspaces(router, centerSvc, peopleSvc, authSvc, os.Getenv("INVITE_LINK_URL"))
		httpadapter.MountPeople(router, peopleSvc, authSvc)
		httpadapter.MountHome(router, &homeuc.Service{Centers: store, Users: store, Schedule: store}, authSvc)
		scheduleSvc := &scheduleuc.Service{Schedule: store, Users: store, Balance: store, Training: store}
		go everyHour(func(ctx context.Context) error { return store.NoticeValidUntil(ctx, time.Now().UTC()) })
		httpadapter.MountAvailability(router, scheduleSvc, authSvc)
		httpadapter.MountBookings(router, scheduleSvc, authSvc)
		httpadapter.MountExercises(router, authSvc)
		httpadapter.MountSolo(router, scheduleSvc, authSvc)
	}

	err := router.Start(":" + port)
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		logger.Get().Error(context.Background(), "server stopped", logger.Field{Key: "error", Val: err})
		os.Exit(1)
	}
}

// everyHour runs a job now and then once an hour, until the process stops.
func everyHour(job func(ctx context.Context) error) {
	for {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		if err := job(ctx); err != nil {
			logger.Get().Error(ctx, "hourly job", logger.Field{Key: "error", Val: err})
		}
		cancel()
		time.Sleep(time.Hour)
	}
}
