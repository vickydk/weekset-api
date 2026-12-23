// Package report is the week of a branch in counts, for the people who run it.
package report

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/vickydk/weekset-api/internal/domain/membership"
	"github.com/vickydk/weekset-api/internal/domain/schedule"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

// quietDays is how long a client can have no session, behind and ahead, before
// the list names them.
const quietDays = 14

// Service reads the week. It never reads a log, a goal or a limit.
type Service struct {
	Schedule port.ScheduleStore
	Centers  port.CenterStore
	Users    port.UserRepository
	Now      func() time.Time
}

// Totals counts how sessions ended.
type Totals struct {
	Completed     int
	Cancelled     int
	LateCancelled int
	NoShow        int
}

// Trainer is one row of the week.
type Trainer struct {
	UserID string
	Name   string
	Totals Totals
}

// Quiet is a client with nothing in the last 14 days and nothing in the next 14.
// LastSession is zero for a client who never trained here.
type Quiet struct {
	UserID      string
	Name        string
	TrainerName string
	LastSession time.Time
}

// Week is one Monday to Sunday at the center. Sessions are the rows behind the
// totals.
type Week struct {
	Start    string
	Totals   Totals
	Previous Totals
	Trainers []Trainer
	Sessions []port.Booking
	Quiet    []Quiet
}

// Weekly is the week that starts on a Monday, or this week when start is empty.
// A manager reads the selected branch. The center account reads every branch, or
// the selected one. A trainer and a client get not found.
func (s *Service) Weekly(ctx context.Context, userID, start string, headers membership.Headers) (Week, error) {
	rows, err := s.Users.Memberships(ctx, userID)
	if err != nil {
		return Week{}, err
	}
	scope, err := membership.Resolve(port.ActorOf(userID, rows), headers, membership.BodyClaim{})
	if err != nil {
		return Week{}, err
	}
	if scope.Role != membership.RoleManager && scope.Role != membership.RoleCenterAdmin {
		return Week{}, user.ErrNotFound
	}
	branchID := scope.BranchID
	if scope.Role == membership.RoleCenterAdmin && headers.BranchID != "" {
		belongs, err := s.Centers.BranchBelongs(ctx, scope.FitnessCenterID, headers.BranchID)
		if err != nil {
			return Week{}, err
		}
		if !belongs {
			return Week{}, user.ErrNotFound
		}
		branchID = headers.BranchID
	}
	zone, err := s.Schedule.CenterZone(ctx, scope.FitnessCenterID)
	if err != nil {
		return Week{}, err
	}
	loc := schedule.Zone(zone)
	now := s.now()
	monday, err := weekStart(start, now, loc)
	if err != nil {
		return Week{}, err
	}
	out := Week{Start: monday.Format(time.DateOnly), Trainers: []Trainer{}, Sessions: []port.Booking{}, Quiet: []Quiet{}}
	sessions, err := s.sessions(ctx, scope.FitnessCenterID, branchID, monday.AddDate(0, 0, -7), monday.AddDate(0, 0, 7))
	if err != nil {
		return Week{}, err
	}
	at := map[string]int{}
	for _, row := range sessions {
		if row.StartsAt.Before(monday) {
			out.Previous.add(row.Status)
			continue
		}
		if !out.Totals.add(row.Status) {
			continue
		}
		out.Sessions = append(out.Sessions, row)
		i, ok := at[row.TrainerUserID]
		if !ok {
			i = len(out.Trainers)
			at[row.TrainerUserID] = i
			out.Trainers = append(out.Trainers, Trainer{UserID: row.TrainerUserID, Name: row.TrainerName})
		}
		out.Trainers[i].Totals.add(row.Status)
	}
	slices.SortStableFunc(out.Trainers, func(a, b Trainer) int { return strings.Compare(a.Name, b.Name) })
	out.Quiet, err = s.quiet(ctx, scope.FitnessCenterID, branchID, now.In(loc))
	return out, err
}

// quiet looks 14 days back and ahead from today, whichever week is open.
func (s *Service) quiet(ctx context.Context, centerID, branchID string, now time.Time) ([]Quiet, error) {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	near, err := s.sessions(ctx, centerID, "", today.AddDate(0, 0, -quietDays), today.AddDate(0, 0, quietDays+1))
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	for _, row := range near {
		switch schedule.Status(row.Status) {
		case schedule.StatusCancelled, schedule.StatusLateCancelled, schedule.StatusDeclined:
		default:
			seen[row.ClientUserID] = true
		}
	}
	people, err := s.Centers.ListPeople(ctx, centerID, branchID, false)
	if err != nil {
		return nil, err
	}
	out := []Quiet{}
	for _, person := range people {
		if person.Role == string(membership.RoleClient) && person.Status == string(membership.StatusActive) && !seen[person.UserID] {
			client := Quiet{UserID: person.UserID, Name: person.DisplayName, TrainerName: person.TrainerName}
			last, err := s.Schedule.ListCompleted(ctx, centerID, person.UserID, "", now, 1)
			if err != nil {
				return nil, err
			}
			if len(last) > 0 {
				client.LastSession = last[0].StartsAt
			}
			out = append(out, client)
		}
	}
	slices.SortStableFunc(out, func(a, b Quiet) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// sessions start inside the range. An hour that only ends in it belongs to the
// day before.
func (s *Service) sessions(ctx context.Context, centerID, branchID string, from, to time.Time) ([]port.Booking, error) {
	rows, err := s.Schedule.ListBookings(ctx, centerID, "", "", from.UTC(), to.UTC())
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(rows, func(row port.Booking) bool {
		return branchID != "" && row.BranchID != branchID || row.StartsAt.Before(from) || !row.StartsAt.Before(to)
	}), nil
}

// add reports whether the status is one of the four totals.
func (t *Totals) add(status string) bool {
	switch schedule.Status(status) {
	case schedule.StatusCompleted:
		t.Completed++
	case schedule.StatusCancelled:
		t.Cancelled++
	case schedule.StatusLateCancelled:
		t.LateCancelled++
	case schedule.StatusNoShow:
		t.NoShow++
	default:
		return false
	}
	return true
}

func weekStart(raw string, now time.Time, loc *time.Location) (time.Time, error) {
	if raw == "" {
		local := now.In(loc)
		back := (int(local.Weekday()) + 6) % 7
		return time.Date(local.Year(), local.Month(), local.Day()-back, 0, 0, 0, 0, loc), nil
	}
	day, err := time.ParseInLocation(time.DateOnly, raw, loc)
	if err != nil || day.Weekday() != time.Monday {
		return time.Time{}, &membership.AccessError{Code: membership.CodeValidation, Message: "a week starts on Monday"}
	}
	return day, nil
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now().UTC()
}
