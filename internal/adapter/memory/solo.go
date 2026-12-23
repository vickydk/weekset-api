package memory

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/vickydk/weekset-api/internal/domain/schedule"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

func (s *Store) SaveSolo(_ context.Context, plan port.SoloPlan, replaceLogged bool) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, old := range s.solos {
		if old.FitnessCenterID != plan.FitnessCenterID || old.ClientUserID != plan.ClientUserID || old.PlanDate != plan.PlanDate {
			continue
		}
		if _, logged := s.soloLogs[old.ID]; logged && !replaceLogged {
			return "", schedule.ErrSoloLogged
		}
		plan.ID = old.ID
		s.solos[i] = plan
		return plan.ID, nil
	}
	s.solos = append(s.solos, plan)
	return plan.ID, nil
}

func (s *Store) solosWhere(centerID string, match func(port.SoloPlan) bool) []port.SoloPlan {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []port.SoloPlan{}
	for _, plan := range s.solos {
		if plan.FitnessCenterID == centerID && match(plan) {
			log, logged := s.soloLogs[plan.ID]
			plan.Logged, plan.Finished = logged, log.Finished
			out = append(out, plan)
		}
	}
	slices.SortFunc(out, func(a, b port.SoloPlan) int { return strings.Compare(a.PlanDate, b.PlanDate) })
	return out
}

func firstSolo(plans []port.SoloPlan) (port.SoloPlan, error) {
	if len(plans) == 0 {
		return port.SoloPlan{}, user.ErrNotFound
	}
	return plans[0], nil
}

func (s *Store) FindSolo(_ context.Context, centerID, clientID, planDate string) (port.SoloPlan, error) {
	return firstSolo(s.solosWhere(centerID, func(plan port.SoloPlan) bool {
		return plan.ClientUserID == clientID && plan.PlanDate == planDate
	}))
}

func (s *Store) FindSoloByID(_ context.Context, centerID, planID string) (port.SoloPlan, error) {
	return firstSolo(s.solosWhere(centerID, func(plan port.SoloPlan) bool { return plan.ID == planID }))
}

func (s *Store) ListSolos(_ context.Context, centerID, clientID, from, to string) ([]port.SoloPlan, error) {
	return s.solosWhere(centerID, func(plan port.SoloPlan) bool {
		return plan.ClientUserID == clientID && plan.PlanDate >= from && plan.PlanDate <= to
	}), nil
}

func (s *Store) DeleteSolo(_ context.Context, centerID, planID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, logged := s.soloLogs[planID]; logged {
		return schedule.ErrSoloLogged
	}
	s.solos = slices.DeleteFunc(s.solos, func(plan port.SoloPlan) bool {
		return plan.FitnessCenterID == centerID && plan.ID == planID
	})
	return nil
}

func (s *Store) SaveSoloLog(_ context.Context, log port.SoloLog, notice port.Notification) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, ok := s.soloLogs[log.PlanID]
	if ok {
		log.ID = old.ID
	}
	if log.Finished && !old.Finished {
		notice.CreatedAt = time.Now().UTC()
		s.notices = append(s.notices, notice)
	}
	log.Finished = log.Finished || old.Finished
	s.soloLogs[log.PlanID] = log
	return nil
}

func (s *Store) FindSoloLog(_ context.Context, centerID, planID string) (port.SoloLog, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	log, ok := s.soloLogs[planID]
	if !ok || log.FitnessCenterID != centerID {
		return port.SoloLog{}, user.ErrNotFound
	}
	return log, nil
}
