package scheduleuc

import (
	"context"
	"errors"
	"slices"

	"github.com/vickydk/weekset-api/internal/domain/membership"
	"github.com/vickydk/weekset-api/internal/domain/schedule"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

// Leaving is what a trainer still holds before the removal.
type Leaving struct {
	Trainer  port.Member
	Clients  []LeavingClient
	Sessions []port.Booking
	// Covers are sessions of other trainers' clients. They go back to the
	// client's own trainer, so nobody chooses.
	Covers []port.Booking
}

// LeavingClient is one person who needs a choice.
type LeavingClient struct {
	UserID      string
	DisplayName string
	Sessions    int
	FixedWeeks  int
}

// ClientChoice is what happens to one client. An empty TrainerUserID cancels
// the sessions.
type ClientChoice struct {
	ClientUserID  string
	TrainerUserID string
}

// Offboarded counts what happened to the future sessions.
type Offboarded struct {
	Moved     int
	Cancelled int
}

// RemovalCheck lists the clients, the future sessions and the fixed weeks of a
// trainer.
func (s *Service) RemovalCheck(ctx context.Context, userID, trainerID string, headers membership.Headers) (Leaving, error) {
	scope, trainer, err := s.leaver(ctx, userID, trainerID, headers)
	if err != nil {
		return Leaving{}, err
	}
	return s.leaving(ctx, scope, trainer)
}

func (s *Service) leaving(ctx context.Context, scope membership.Scope, trainer port.Member) (Leaving, error) {
	out := Leaving{Trainer: trainer, Clients: []LeavingClient{}, Sessions: []port.Booking{}, Covers: []port.Booking{}}
	open, err := s.Schedule.OpenOf(ctx, scope.FitnessCenterID, trainer.UserID, s.now())
	if err != nil {
		return Leaving{}, err
	}
	assigned, err := s.Schedule.AssignedClients(ctx, scope.FitnessCenterID, trainer.UserID)
	if err != nil {
		return Leaving{}, err
	}
	at := map[string]int{}
	for _, client := range assigned {
		at[client.UserID] = len(out.Clients)
		out.Clients = append(out.Clients, LeavingClient{UserID: client.UserID, DisplayName: client.DisplayName})
	}
	series := map[string]bool{}
	for _, row := range open {
		if row.CoverFor != "" && row.CoverFor != trainer.UserID {
			out.Covers = append(out.Covers, row)
			continue
		}
		out.Sessions = append(out.Sessions, row)
		i, ok := at[row.ClientUserID]
		if !ok {
			i = len(out.Clients)
			at[row.ClientUserID] = i
			out.Clients = append(out.Clients, LeavingClient{UserID: row.ClientUserID, DisplayName: row.ClientName})
		}
		out.Clients[i].Sessions++
		if row.SeriesID != "" && !series[row.SeriesID] {
			series[row.SeriesID] = true
			out.Clients[i].FixedWeeks++
		}
	}
	return out, nil
}

// Offboard carries out a choice for every client and then removes the trainer.
// A session whose new trainer is not free is cancelled. A cancel here never
// uses a session. All of it happens, or none.
func (s *Service) Offboard(ctx context.Context, userID, trainerID string, choices []ClientChoice, headers membership.Headers) (Offboarded, error) {
	scope, trainer, err := s.leaver(ctx, userID, trainerID, headers)
	if err != nil {
		return Offboarded{}, err
	}
	chosen := map[string]string{}
	hold := []string{trainerID}
	for _, choice := range choices {
		if _, twice := chosen[choice.ClientUserID]; twice || choice.TrainerUserID == trainerID {
			return Offboarded{}, invalid("choose another trainer")
		}
		chosen[choice.ClientUserID] = choice.TrainerUserID
		if choice.TrainerUserID != "" {
			hold = append(hold, choice.TrainerUserID)
		}
	}
	var done Offboarded
	err = s.Schedule.Atomic(ctx, func(ctx context.Context) error {
		done = Offboarded{}
		// One order for everybody, so two removals cannot wait for each other.
		slices.Sort(hold)
		for _, id := range slices.Compact(hold) {
			if err := s.Schedule.HoldTrainer(ctx, id); err != nil {
				return err
			}
		}
		left, err := s.leaving(ctx, scope, trainer)
		if err != nil {
			return err
		}
		for _, row := range slices.Concat(left.Sessions, left.Covers) {
			if !row.StartsAt.After(s.now()) {
				return schedule.ErrStarted
			}
		}
		for _, client := range left.Clients {
			if _, ok := chosen[client.UserID]; !ok {
				return schedule.ErrChoiceMissing
			}
		}
		for _, client := range left.Clients {
			if err := s.handOver(ctx, scope, trainer, client, chosen[client.UserID], left.Sessions, &done); err != nil {
				return err
			}
		}
		for _, row := range left.Covers {
			if err := s.giveBack(ctx, scope, row, &done); err != nil {
				return err
			}
		}
		if err := s.Schedule.ClearHours(ctx, scope.FitnessCenterID, trainerID); err != nil {
			return err
		}
		if err := s.Centers.DeleteMembership(ctx, scope.FitnessCenterID, trainerID); err != nil {
			return err
		}
		return s.Schedule.AddAudit(ctx, scope.FitnessCenterID, port.AuditEvent{
			ActorID: scope.UserID, Action: "trainer.offboard", EntityType: "user", EntityID: trainerID,
		})
	})
	if err != nil {
		return Offboarded{}, err
	}
	return done, nil
}

// handOver moves one client and their sessions to the next trainer, or cancels
// the sessions when next is empty.
func (s *Service) handOver(ctx context.Context, scope membership.Scope, trainer port.Member, client LeavingClient, next string, sessions []port.Booking, done *Offboarded) error {
	kind := "trainer_left"
	if next != "" {
		if err := s.assignTo(ctx, scope, trainer, client.UserID, next); err != nil {
			return err
		}
		kind = "trainer_assigned"
	}
	if err := s.tellAbout(ctx, scope.FitnessCenterID, client.UserID, "", kind); err != nil {
		return err
	}
	told := map[string]bool{}
	for _, row := range sessions {
		if row.ClientUserID != client.UserID {
			continue
		}
		if next != "" {
			moved, err := s.takeOver(ctx, row, trainer.UserID, next)
			if err != nil {
				return err
			}
			if moved {
				done.Moved++
				continue
			}
		}
		// One notice for a fixed week, however many dates it has.
		quiet := row.SeriesID != "" && told[row.SeriesID]
		told[row.SeriesID] = true
		if err := s.cancelForClient(ctx, scope, row, quiet); err != nil {
			return err
		}
		done.Cancelled++
	}
	return nil
}

// takeOver gives one session to the next trainer. A session somebody covers
// keeps that person. It returns false when the next trainer is not free.
func (s *Service) takeOver(ctx context.Context, row port.Booking, leaving, next string) (bool, error) {
	to, coverFor := next, ""
	if row.TrainerUserID != leaving && row.TrainerUserID != next {
		to, coverFor = row.TrainerUserID, next
	} else if row.TrainerUserID != next {
		free, err := s.freeFor(ctx, row, next)
		if err != nil || !free {
			return false, err
		}
	}
	err := s.Schedule.GiveTo(ctx, row.FitnessCenterID, row.ID, to, coverFor)
	if errors.Is(err, schedule.ErrHourBooked) {
		return false, nil
	}
	return err == nil, err
}

// giveBack ends a cover by the leaving trainer.
func (s *Service) giveBack(ctx context.Context, scope membership.Scope, row port.Booking, done *Offboarded) error {
	own, err := s.Centers.FindMember(ctx, row.FitnessCenterID, row.CoverFor)
	if err != nil && !errors.Is(err, user.ErrNotFound) {
		return err
	}
	if err == nil && own.Status == string(membership.StatusActive) {
		moved, err := s.takeOver(ctx, row, row.TrainerUserID, row.CoverFor)
		if err != nil {
			return err
		}
		if moved {
			done.Moved++
			if err := s.tell(ctx, row.FitnessCenterID, row.CoverFor, row.ID, "cover_returned"); err != nil {
				return err
			}
			return s.tell(ctx, row.FitnessCenterID, row.ClientUserID, row.ID, "trainer_changed")
		}
		if err := s.tell(ctx, row.FitnessCenterID, row.CoverFor, row.ID, "cancelled"); err != nil {
			return err
		}
	}
	done.Cancelled++
	return s.cancelForClient(ctx, scope, row, false)
}

func (s *Service) cancelForClient(ctx context.Context, scope membership.Scope, row port.Booking, quiet bool) error {
	err := s.Schedule.SaveOutcome(ctx, row.FitnessCenterID, row.ID, scope.UserID, schedule.Status(row.Status), schedule.Outcome{Status: schedule.StatusCancelled})
	if err != nil {
		return refuse(err, schedule.ErrCannotCancel)
	}
	if quiet {
		return nil
	}
	kind := "cancelled"
	if row.SeriesID != "" {
		kind = "series_cancelled"
	}
	return s.tell(ctx, row.FitnessCenterID, row.ClientUserID, row.ID, kind)
}

func (s *Service) assignTo(ctx context.Context, scope membership.Scope, from port.Member, clientID, trainerID string) error {
	next, err := s.Centers.FindMember(ctx, scope.FitnessCenterID, trainerID)
	if errors.Is(err, user.ErrNotFound) || err == nil && (next.Role != string(membership.RoleTrainer) ||
		next.Status != string(membership.StatusActive) || next.BranchID != from.BranchID) {
		return invalid("trainer is not at this branch")
	}
	if err != nil {
		return err
	}
	client, err := s.Centers.FindMember(ctx, scope.FitnessCenterID, clientID)
	if err != nil {
		return err
	}
	err = s.Centers.AssignTrainer(ctx, port.Assignment{
		ID: newID(), FitnessCenterID: scope.FitnessCenterID, BranchID: next.BranchID, ClientUserID: clientID, TrainerUserID: trainerID,
		ClientMembershipID: client.MembershipID, TrainerMembershipID: next.MembershipID,
	})
	if err != nil {
		return err
	}
	if err := s.Schedule.GiveSeries(ctx, scope.FitnessCenterID, clientID, from.UserID, trainerID); err != nil {
		return err
	}
	return s.tellAbout(ctx, scope.FitnessCenterID, trainerID, clientID, "client_assigned")
}

// tellAbout is a notice about a person and not about one session.
func (s *Service) tellAbout(ctx context.Context, centerID, userID, clientID, kind string) error {
	return s.Schedule.AddNotification(ctx, port.Notification{
		ID: newID(), FitnessCenterID: centerID, UserID: userID, Kind: kind, ClientUserID: clientID,
	})
}

// leaver is a trainer the caller may remove. Anyone else gets not found.
func (s *Service) leaver(ctx context.Context, userID, trainerID string, headers membership.Headers) (membership.Scope, port.Member, error) {
	scope, err := s.scope(ctx, userID, headers)
	if err != nil {
		return membership.Scope{}, port.Member{}, err
	}
	if scope.Role != membership.RoleManager && scope.Role != membership.RoleCenterAdmin {
		return membership.Scope{}, port.Member{}, user.ErrNotFound
	}
	member, err := s.Centers.FindMember(ctx, scope.FitnessCenterID, trainerID)
	if err != nil {
		return membership.Scope{}, port.Member{}, err
	}
	if member.Role != string(membership.RoleTrainer) || scope.Role == membership.RoleManager && member.BranchID != scope.BranchID {
		return membership.Scope{}, port.Member{}, user.ErrNotFound
	}
	return scope, member, nil
}
