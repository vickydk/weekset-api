// Weekset API. "api" serves requests. "api migrate" brings the database to the
// newest version and stops, and a release runs it before the new version starts.
//
//	@title                      Weekset API
//	@version                    1
//	@description                Sessions, balances and logs for a trainer and their clients. Every time is UTC. The role and the center come from the membership, never from a body.
//	@securityDefinitions.apikey BearerAuth
//	@in                         header
//	@name                       Authorization
package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"time"

	echoswagger "github.com/swaggo/echo-swagger"

	_ "github.com/vickydk/weekset-api/docs" // the API docs behind /docs
	"github.com/vickydk/weekset-api/internal/adapter/fcm"
	"github.com/vickydk/weekset-api/internal/adapter/firebaseauth"
	httpadapter "github.com/vickydk/weekset-api/internal/adapter/http"
	"github.com/vickydk/weekset-api/internal/adapter/postgres"
	"github.com/vickydk/weekset-api/internal/platform/logger"
	outbound "github.com/vickydk/weekset-api/internal/port"
	authuc "github.com/vickydk/weekset-api/internal/usecase/auth"
	centeruc "github.com/vickydk/weekset-api/internal/usecase/center"
	homeuc "github.com/vickydk/weekset-api/internal/usecase/home"
	peopleuc "github.com/vickydk/weekset-api/internal/usecase/people"
	pushuc "github.com/vickydk/weekset-api/internal/usecase/push"
	reportuc "github.com/vickydk/weekset-api/internal/usecase/report"
	scheduleuc "github.com/vickydk/weekset-api/internal/usecase/schedule"
)

func main() {
	if len(os.Args) > 1 {
		if os.Args[1] != "migrate" {
			fail("usage: api [migrate]", errors.New("unknown command"))
		}
		if err := postgres.Migrate(os.Getenv("DATABASE_URL")); err != nil {
			fail("migrate", err)
		}
		logger.Get().Info(context.Background(), "migrated")
		return
	}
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
			fail("database", err)
		}
		defer store.Close()
		ping = store.Ping
	}
	router := httpadapter.NewRouter(ping)
	if os.Getenv("APP_ENV") == "development" {
		router.GET("/docs/*", echoswagger.WrapHandler)
	}
	if store != nil {
		projectID, emulator := os.Getenv("FIREBASE_PROJECT_ID"), os.Getenv("FIREBASE_AUTH_EMULATOR_HOST")
		verifier, err := firebaseauth.New(os.Getenv("APP_ENV"), projectID, emulator)
		if err != nil {
			fail("configuration", err)
		}
		if projectID == "" {
			logger.Get().Info(context.Background(), "FIREBASE_PROJECT_ID is empty, so nobody can sign in")
		}
		alerts, err := pushSender(os.Getenv("FIREBASE_CREDENTIALS_FILE"))
		if err != nil {
			fail("configuration", err)
		}
		authSvc := &authuc.Service{Users: store, Verifier: verifier}
		httpadapter.MountAuth(router, authSvc)
		peopleSvc := &peopleuc.Service{Centers: store, Users: store, Workspaces: store, Schedule: store}
		centerSvc := &centeruc.Service{
			Centers:    store,
			Workspaces: store,
			Users:      store,
			Auth:       authSvc,
		}
		httpadapter.MountCenter(router, centerSvc, peopleSvc, authSvc)
		httpadapter.MountWorkspaces(router, centerSvc, peopleSvc, authSvc, os.Getenv("INVITE_LINK_URL"))
		httpadapter.MountPeople(router, peopleSvc, authSvc)
		httpadapter.MountHome(router, &homeuc.Service{Centers: store, Users: store, Schedule: store}, authSvc)
		scheduleSvc := &scheduleuc.Service{Schedule: store, Users: store, Balance: store, Training: store, Centers: store}
		go every(time.Hour, "balance notices", func(ctx context.Context) error { return store.NoticeValidUntil(ctx, time.Now().UTC()) })
		httpadapter.MountAvailability(router, scheduleSvc, authSvc)
		httpadapter.MountBookings(router, scheduleSvc, authSvc)
		httpadapter.MountExercises(router, store, authSvc)
		httpadapter.MountReports(router, &reportuc.Service{Schedule: store, Centers: store, Users: store}, authSvc)
		pushSvc := &pushuc.Service{Store: store, Sender: alerts}
		go every(pushEvery, "push", func(ctx context.Context) error {
			_, err := pushSvc.Deliver(ctx)
			return err
		})
		httpadapter.MountDevices(router, pushSvc, authSvc)
		httpadapter.MountCrashes(router, authSvc)
		httpadapter.MountSolo(router, scheduleSvc, authSvc)
	}

	err := router.Start(":" + port)
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		fail("server stopped", err)
	}
}

const pushEvery = 5 * time.Second

func fail(what string, err error) {
	logger.Get().Error(context.Background(), what, logger.Field{Key: "error", Val: err})
	os.Exit(1)
}

// pushSender is off until there is a Firebase project.
func pushSender(path string) (outbound.PushSender, error) {
	if path == "" {
		return fcm.Off{}, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return fcm.New(raw)
}

// every runs a job now and then again after each wait, until the process stops.
func every(wait time.Duration, name string, job func(ctx context.Context) error) {
	for {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		if err := job(ctx); err != nil {
			logger.Get().Error(ctx, name, logger.Field{Key: "error", Val: err})
		}
		cancel()
		time.Sleep(wait)
	}
}
