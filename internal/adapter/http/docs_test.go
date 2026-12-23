package httpadapter

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vickydk/weekset-api/internal/adapter/memory"
	centeruc "github.com/vickydk/weekset-api/internal/usecase/center"
	homeuc "github.com/vickydk/weekset-api/internal/usecase/home"
	peopleuc "github.com/vickydk/weekset-api/internal/usecase/people"
	pushuc "github.com/vickydk/weekset-api/internal/usecase/push"
	reportuc "github.com/vickydk/weekset-api/internal/usecase/report"
	scheduleuc "github.com/vickydk/weekset-api/internal/usecase/schedule"
)

func TestEveryRouteIsInTheDocs(t *testing.T) {
	e, authSvc := NewRouter(nil), testAuth(memory.NewStore())
	people, centers, week := &peopleuc.Service{}, &centeruc.Service{}, &scheduleuc.Service{}
	MountAuth(e, authSvc)
	MountCenter(e, centers, people, authSvc)
	MountWorkspaces(e, centers, people, authSvc, "")
	MountPeople(e, people, authSvc)
	MountHome(e, &homeuc.Service{}, authSvc)
	MountAvailability(e, week, authSvc)
	MountBookings(e, week, authSvc)
	MountExercises(e, memory.NewStore(), authSvc)
	MountReports(e, &reportuc.Service{}, authSvc)
	MountDevices(e, &pushuc.Service{}, authSvc)
	MountSolo(e, week, authSvc)
	MountCrashes(e, authSvc)

	raw, err := os.ReadFile("../../../docs/swagger.json")
	require.NoError(t, err)
	var docs struct {
		Paths map[string]map[string]any `json:"paths"`
	}
	require.NoError(t, json.Unmarshal(raw, &docs))
	param := regexp.MustCompile(`:(\w+)`)
	routes := 0
	for _, route := range e.Routes() {
		if strings.Contains(route.Method, "echo_route") {
			continue
		}
		routes++
		path := param.ReplaceAllString(route.Path, "{$1}")
		assert.Contains(t, docs.Paths[path], strings.ToLower(route.Method), path)
	}
	documented := 0
	for _, methods := range docs.Paths {
		documented += len(methods)
	}
	assert.Equal(t, routes, documented, "the docs name a route that is gone")
}
