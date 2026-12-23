package home

import (
	"context"
	"time"

	"github.com/vickydk/weekset-api/internal/domain/membership"
	"github.com/vickydk/weekset-api/internal/domain/schedule"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

// Service builds the first tab for the caller's role.
type Service struct {
	Centers  port.CenterStore
	Users    port.UserRepository
	Schedule port.ScheduleStore
	Now      func() time.Time
}

// Card is one dashboard. Workout fields are never set.
type Card struct {
	Role          string
	Question      string
	CenterName    string
	BranchName    string
	EmptyTitle    string
	EmptyMessage  string
	PrimaryAction string
	Attention     []Attention
	Sessions      []Session
	Requests      []Request
	Branches      []BranchLoad
	Solo          *SoloDay
}

// Request is an hour a client asked for, on any day ahead. A fixed week is one
// request with every waiting date.
type Request struct {
	BookingID  string
	SeriesID   string
	ClientName string
	Dates      []RequestDate
}

// RequestDate is one waiting hour. Day and Time are the center's.
type RequestDate struct {
	StartsAt time.Time
	Day      string
	Time     string
}

// Attention is one thing a manager or the center should do.
type Attention struct {
	Label  string
	Action string
}

// SoloDay is the client's plan when one exists. A missing plan stays nil.
type SoloDay struct {
	Count  int
	First  string
	PlanID string
	Logged bool
}

// Session is a timetable row. Time is the clock at the center. It has no note,
// sets, reps, or load.
type Session struct {
	ID          string
	Time        string
	StartsAt    time.Time
	ClientName  string
	TrainerName string
	BranchName  string
	Status      string
	HasLog      bool
	Coming      bool
	ByTrainer   bool
	Counts      *bool
}

// BranchLoad is one branch on the fitness-center dashboard.
type BranchLoad struct {
	Name             string
	SessionsToday    int
	RequestsWaiting  int
	ClientsWithoutPT int
	HasManager       bool
}

// Home returns the cards for this caller. A wrong center or branch is not found.
func (s *Service) Home(ctx context.Context, userID string, headers membership.Headers) (Card, error) {
	rows, err := s.Users.Memberships(ctx, userID)
	if err != nil {
		return Card{}, err
	}
	actor, err := actorFrom(userID, rows)
	if err != nil {
		return Card{}, err
	}
	scope, err := membership.Resolve(actor, headers, membership.BodyClaim{})
	if err != nil {
		return Card{}, err
	}
	name := centerLabel(rows, scope.FitnessCenterID)
	switch scope.Role {
	case membership.RoleClient:
		card := Card{
			Role: string(scope.Role), Question: "What do I do next?",
			CenterName: name, BranchName: branchLabel(rows, scope),
			EmptyTitle: "No session today", EmptyMessage: "See open hours.",
			PrimaryAction: "See open hours",
			Attention:     []Attention{}, Sessions: []Session{}, Branches: []BranchLoad{},
		}
		return s.withToday(ctx, scope, card)
	case membership.RoleTrainer:
		rules, err := s.Centers.CountTrainerRules(ctx, scope.FitnessCenterID, userID)
		if err != nil {
			return Card{}, err
		}
		action := "Set hours"
		if rules > 0 {
			action = "Your hours are open."
		}
		card := Card{
			Role: string(scope.Role), Question: "Who needs me today?",
			CenterName: name, BranchName: branchLabel(rows, scope),
			EmptyTitle: "No one booked.", EmptyMessage: action, PrimaryAction: action,
			Attention: []Attention{}, Sessions: []Session{}, Branches: []BranchLoad{},
		}
		return s.withToday(ctx, scope, card)
	case membership.RoleManager:
		return s.manager(ctx, scope, name)
	case membership.RoleCenterAdmin:
		return s.center(ctx, scope, name)
	default:
		return Card{}, &membership.AccessError{Code: membership.CodeForbidden, Message: "forbidden"}
	}
}

func (s *Service) manager(ctx context.Context, scope membership.Scope, centerName string) (Card, error) {
	people, err := s.Centers.ListPeople(ctx, scope.FitnessCenterID, scope.BranchID, false)
	if err != nil {
		return Card{}, err
	}
	invites, err := s.Centers.ListOpenInvites(ctx, scope.FitnessCenterID)
	if err != nil {
		return Card{}, err
	}
	attention := []Attention{}
	for _, person := range people {
		if person.Role == string(membership.RoleClient) && person.TrainerName == "" {
			attention = append(attention, Attention{Label: person.DisplayName + " has no PT", Action: "Assign"})
		}
	}
	for _, invite := range invites {
		if contains(invite.BranchIDs, scope.BranchID) && invite.Role != string(membership.RoleManager) {
			attention = append(attention, Attention{Label: invite.Email + " has not accepted", Action: "Invite"})
		}
	}
	branch := ""
	for _, person := range people {
		if person.BranchName != "" {
			branch = person.BranchName
			break
		}
	}
	if branch == "" {
		branches, err := s.Centers.ListBranches(ctx, scope.FitnessCenterID)
		if err != nil {
			return Card{}, err
		}
		for _, item := range branches {
			if item.ID == scope.BranchID {
				branch = item.Name
			}
		}
	}
	card := Card{
		Role: "manager", Question: "What is stuck at this branch?",
		CenterName: centerName, BranchName: branch,
		EmptyTitle: "No one at this branch yet", EmptyMessage: "Invite.",
		PrimaryAction: "Invite",
		Attention:     attention, Sessions: []Session{}, Branches: []BranchLoad{},
	}
	if len(attention) > 0 {
		card.PrimaryAction = attention[0].Action
		card.EmptyTitle = ""
	}
	if len(attention) > 2 {
		card.Attention = attention[:2]
	}
	return s.withToday(ctx, scope, card)
}

func (s *Service) center(ctx context.Context, scope membership.Scope, centerName string) (Card, error) {
	branches, err := s.Centers.ListBranches(ctx, scope.FitnessCenterID)
	if err != nil {
		return Card{}, err
	}
	people, err := s.Centers.ListPeople(ctx, scope.FitnessCenterID, "", true)
	if err != nil {
		return Card{}, err
	}
	loads := make([]BranchLoad, 0, len(branches))
	needsManager := ""
	for _, branch := range branches {
		load := BranchLoad{Name: branch.Name}
		hasManager := false
		for _, person := range people {
			if person.BranchID != branch.ID && person.BranchName != branch.Name {
				continue
			}
			if person.Role == string(membership.RoleManager) {
				hasManager = true
			}
			if person.Role == string(membership.RoleClient) && person.TrainerName == "" {
				load.ClientsWithoutPT++
			}
		}
		load.HasManager = hasManager
		if !hasManager && needsManager == "" {
			needsManager = branch.Name
		}
		loads = append(loads, load)
	}
	card := Card{
		Role: "center_admin", Question: "Which branch needs an owner?",
		CenterName: centerName, PrimaryAction: "Invite a manager",
		Attention: []Attention{}, Sessions: []Session{}, Branches: loads,
	}
	if needsManager != "" {
		card.EmptyTitle = "Invite a manager for " + needsManager + "."
		card.EmptyMessage = card.EmptyTitle
	}
	return s.withToday(ctx, scope, card)
}

func (s *Service) withToday(ctx context.Context, scope membership.Scope, card Card) (Card, error) {
	if s.Schedule == nil {
		return card, nil
	}
	zone, err := s.Schedule.CenterZone(ctx, scope.FitnessCenterID)
	if err != nil {
		return Card{}, err
	}
	loc := schedule.Zone(zone)
	now := s.now()
	from, to := schedule.DayBounds(now, loc)
	rows, err := s.Schedule.ListBookings(ctx, scope.FitnessCenterID, "", "", from, to)
	if err != nil {
		return Card{}, err
	}
	sessions := []Session{}
	for _, row := range rows {
		switch scope.Role {
		case membership.RoleClient:
			if row.ClientUserID != scope.UserID {
				continue
			}
		case membership.RoleTrainer:
			if row.TrainerUserID != scope.UserID {
				continue
			}
		case membership.RoleManager:
			if row.BranchID != scope.BranchID {
				continue
			}
		}
		sessions = append(sessions, Session{
			ID: row.ID, Time: row.StartsAt.In(loc).Format("15:04"), StartsAt: row.StartsAt,
			ClientName: row.ClientName, TrainerName: row.TrainerName,
			BranchName: card.BranchName, Status: row.Status, HasLog: row.HasLog, Coming: !row.ComingAt.IsZero(), ByTrainer: row.ByTrainer, Counts: row.Counts,
		})
	}
	card.Sessions = sessions
	if scope.Role == membership.RoleTrainer {
		card.Requests, err = s.requests(ctx, scope, now, loc)
		if err != nil {
			return Card{}, err
		}
	}
	if scope.Role == membership.RoleClient {
		today := schedule.LocalDay(now, loc)
		plan, err := s.Schedule.FindSolo(ctx, scope.FitnessCenterID, scope.UserID, today)
		if err == nil && len(plan.Items) > 0 {
			card.Solo = &SoloDay{Count: len(plan.Items), First: plan.Items[0].Slug + plan.Items[0].CustomName, PlanID: plan.ID, Logged: plan.Logged}
		}
	}
	return card, nil
}

// requests is every hour that still waits for this trainer, soonest first.
func (s *Service) requests(ctx context.Context, scope membership.Scope, now time.Time, loc *time.Location) ([]Request, error) {
	rows, err := s.Schedule.ListBookings(ctx, scope.FitnessCenterID, "", scope.UserID, now, now.AddDate(1, 0, 0))
	if err != nil {
		return nil, err
	}
	out := []Request{}
	bySeries := map[string]int{}
	for _, row := range rows {
		if row.Status != string(schedule.StatusRequested) {
			continue
		}
		date := RequestDate{
			StartsAt: row.StartsAt, Day: schedule.LocalDay(row.StartsAt, loc), Time: row.StartsAt.In(loc).Format("15:04"),
		}
		if at, ok := bySeries[row.SeriesID]; ok && row.SeriesID != "" {
			out[at].Dates = append(out[at].Dates, date)
			continue
		}
		bySeries[row.SeriesID] = len(out)
		out = append(out, Request{
			BookingID: row.ID, SeriesID: row.SeriesID, ClientName: row.ClientName, Dates: []RequestDate{date},
		})
	}
	return out, nil
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now().UTC()
}

func actorFrom(userID string, rows []port.MembershipView) (membership.Actor, error) {
	if len(rows) == 0 {
		return membership.Actor{}, user.ErrUnauthorized
	}
	out := make([]membership.Membership, 0, len(rows))
	for _, row := range rows {
		item := membership.Membership{
			FitnessCenterID: row.FitnessCenterID,
			Role:            membership.Role(row.Role),
			Status:          membership.Status(row.Status),
			BranchID:        row.BranchID,
		}
		for _, branch := range row.Branches {
			item.BranchIDs = append(item.BranchIDs, branch.ID)
		}
		out = append(out, item)
	}
	return membership.Actor{UserID: userID, Memberships: out}, nil
}

func centerLabel(rows []port.MembershipView, centerID string) string {
	for _, row := range rows {
		if row.FitnessCenterID == centerID && row.CenterName != "" {
			return row.CenterName
		}
	}
	return ""
}

func branchLabel(rows []port.MembershipView, scope membership.Scope) string {
	for _, row := range rows {
		if row.FitnessCenterID != scope.FitnessCenterID {
			continue
		}
		if row.BranchName != "" {
			return row.BranchName
		}
		for _, branch := range row.Branches {
			if branch.ID == scope.BranchID {
				return branch.Name
			}
		}
	}
	return ""
}

func contains(ids []string, want string) bool {
	for _, id := range ids {
		if id == want {
			return true
		}
	}
	return false
}
