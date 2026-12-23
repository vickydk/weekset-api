package memory

import (
	"context"
	"slices"
	"sort"
	"time"

	"github.com/vickydk/weekset-api/internal/domain/schedule"
	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

type heldHour struct {
	CenterID  string
	TrainerID string
	StartsAt  time.Time
	EndsAt    time.Time
}

type auditEvent struct {
	ID       string
	CenterID string
	ActorID  string
	Action   string
	Entity   string
	EntityID string
}

func (s *Store) ReplaceRules(_ context.Context, centerID, branchID, trainerID string, rules []port.AvailabilityRule) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := make([]port.AvailabilityRule, 0, len(s.rules)+len(rules))
	for _, rule := range s.rules {
		if rule.FitnessCenterID == centerID && rule.TrainerUserID == trainerID {
			continue
		}
		next = append(next, rule)
	}
	for _, rule := range rules {
		rule.FitnessCenterID = centerID
		rule.BranchID = branchID
		rule.TrainerUserID = trainerID
		next = append(next, rule)
	}
	s.rules = next
	return nil
}

func (s *Store) ListRules(_ context.Context, centerID, trainerID string) ([]port.AvailabilityRule, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []port.AvailabilityRule{}
	for _, rule := range s.rules {
		if rule.FitnessCenterID == centerID && rule.TrainerUserID == trainerID {
			out = append(out, rule)
		}
	}
	return out, nil
}

func (s *Store) AddException(_ context.Context, exception port.AvailabilityException) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.exceptions = append(s.exceptions, exception)
	return nil
}

func (s *Store) DeleteException(_ context.Context, trainerID, exceptionID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := make([]port.AvailabilityException, 0, len(s.exceptions))
	found := false
	for _, exception := range s.exceptions {
		if exception.ID == exceptionID && exception.TrainerUserID == trainerID {
			found = true
			continue
		}
		next = append(next, exception)
	}
	if !found {
		return user.ErrNotFound
	}
	s.exceptions = next
	return nil
}

func (s *Store) ListExceptions(_ context.Context, centerID, trainerID string, from, to time.Time) ([]port.AvailabilityException, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []port.AvailabilityException{}
	for _, exception := range s.exceptions {
		if exception.FitnessCenterID != centerID || exception.TrainerUserID != trainerID {
			continue
		}
		if exception.StartsAt.Before(to) && exception.EndsAt.After(from) {
			out = append(out, exception)
		}
	}
	return out, nil
}

func (s *Store) ListHeld(_ context.Context, centerID, trainerID string, from, to time.Time) ([]port.HeldHour, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []port.HeldHour{}
	for _, hour := range s.hours("") {
		if hour.CenterID == centerID && hour.TrainerID == trainerID && hour.StartsAt.Before(to) && hour.EndsAt.After(from) {
			out = append(out, port.HeldHour{StartsAt: hour.StartsAt, EndsAt: hour.EndsAt})
		}
	}
	return out, nil
}

// hours is every hour a trainer cannot give away: open sessions, and the new
// hour of a move that still waits. except is a booking that does not count.
// The caller holds the lock.
func (s *Store) hours(except string) []heldHour {
	out := []heldHour{}
	for _, booking := range s.bookings {
		if booking.ID == except {
			continue
		}
		if schedule.HoldsSlot(schedule.Status(booking.Status)) {
			out = append(out, heldHour{booking.FitnessCenterID, booking.TrainerUserID, booking.StartsAt, booking.EndsAt})
		}
		if move := s.waiting(booking); move != nil {
			out = append(out, heldHour{booking.FitnessCenterID, booking.TrainerUserID, move.StartsAt, move.EndsAt})
		}
	}
	return out
}

func (s *Store) taken(trainerID, except string, start, end time.Time) bool {
	return slices.ContainsFunc(s.hours(except), func(hour heldHour) bool {
		return hour.TrainerID == trainerID && start.Before(hour.EndsAt) && hour.StartsAt.Before(end)
	})
}

// waiting is the booking's move, unless the deadline passed.
func (s *Store) waiting(booking port.Booking) *port.PendingMove {
	if booking.Move == nil || !booking.Move.ExpiresAt.After(s.now()) {
		return nil
	}
	return booking.Move
}

// SetClock is how a test moves the store's time.
func (s *Store) SetClock(now func() time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clock = now
}

func (s *Store) now() time.Time {
	if s.clock != nil {
		return s.clock()
	}
	return time.Now().UTC()
}

func (s *Store) CenterZone(_ context.Context, centerID string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	zone := s.zones[centerID]
	if zone == "" {
		return "UTC", nil
	}
	return zone, nil
}

func (s *Store) AssignedTrainer(_ context.Context, centerID, clientUserID string) (string, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	assignment, ok := s.assignments[memberKey(clientUserID, centerID)]
	if !ok {
		return "", "", user.ErrNotFound
	}
	return assignment.TrainerUserID, assignment.BranchID, nil
}

func (s *Store) InsertBooking(_ context.Context, booking port.Booking) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.insert(booking)
}

// insert keeps the trainer's rule of this moment. The caller holds the lock.
func (s *Store) insert(booking port.Booking) error {
	if schedule.HoldsSlot(schedule.Status(booking.Status)) && s.taken(booking.TrainerUserID, "", booking.StartsAt, booking.EndsAt) {
		return schedule.ErrHourBooked
	}
	rule, ok := s.policies[memberKey(booking.TrainerUserID, booking.FitnessCenterID)]
	if !ok {
		rule = schedule.DefaultPolicy
	}
	booking.Rule = rule
	s.bookings = append(s.bookings, booking)
	return nil
}

func (s *Store) ListBookings(_ context.Context, centerID, clientID, trainerID string, from, to time.Time) ([]port.Booking, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []port.Booking{}
	for _, booking := range s.bookings {
		if booking.FitnessCenterID != centerID {
			continue
		}
		if clientID != "" && booking.ClientUserID != clientID {
			continue
		}
		if trainerID != "" && booking.TrainerUserID != trainerID {
			continue
		}
		if !booking.StartsAt.Before(to) || !booking.EndsAt.After(from) {
			continue
		}
		out = append(out, s.named(booking))
	}
	return out, nil
}

func (s *Store) ListCompleted(ctx context.Context, centerID, clientID, trainerID string, before time.Time, limit int) ([]port.Booking, error) {
	rows, err := s.ListBookings(ctx, centerID, clientID, "", time.Time{}, before)
	if err != nil {
		return nil, err
	}
	out := []port.Booking{}
	for _, row := range rows {
		theirs := trainerID == "" || row.TrainerUserID == trainerID || row.CoverFor == trainerID
		if row.Status == string(schedule.StatusCompleted) && theirs {
			out = append(out, row)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartsAt.After(out[j].StartsAt) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *Store) FindBooking(_ context.Context, centerID, bookingID string) (port.Booking, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, booking := range s.bookings {
		if booking.FitnessCenterID == centerID && booking.ID == bookingID {
			return s.named(booking), nil
		}
	}
	return port.Booking{}, user.ErrNotFound
}

func (s *Store) ChangeStatus(_ context.Context, centerID, bookingID string, from []schedule.Status, to schedule.Status) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, booking := range s.bookings {
		if booking.FitnessCenterID != centerID || booking.ID != bookingID {
			continue
		}
		if !slices.Contains(from, schedule.Status(booking.Status)) {
			return schedule.ErrStatusChanged
		}
		s.setStatus(i, to)
		return nil
	}
	return user.ErrNotFound
}

func (s *Store) ChangeSeriesStatus(_ context.Context, centerID, seriesID string, from, to schedule.Status) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := 0
	for i, booking := range s.bookings {
		if booking.FitnessCenterID == centerID && booking.SeriesID == seriesID && booking.Status == string(from) {
			s.setStatus(i, to)
			changed++
		}
	}
	return changed, nil
}

// setStatus ends a waiting move when the session ends. The caller holds the lock.
func (s *Store) setStatus(i int, to schedule.Status) {
	s.bookings[i].Status = string(to)
	if !schedule.HoldsSlot(to) {
		s.bookings[i].Move = nil
	}
	if to == schedule.StatusDeclined {
		counts := false
		s.bookings[i].Counts = &counts
	}
}

// named fills the display names and has_log, which Postgres joins.
func (s *Store) named(booking port.Booking) port.Booking {
	booking.Move = s.waiting(booking)
	if account, ok := s.users[booking.ClientUserID]; ok {
		booking.ClientName = account.DisplayName
	}
	if account, ok := s.users[booking.TrainerUserID]; ok {
		booking.TrainerName = account.DisplayName
	}
	if account, ok := s.users[booking.CoverFor]; ok {
		booking.CoverForName = account.DisplayName
	}
	for _, log := range s.logs {
		if log.BookingID == booking.ID {
			booking.HasLog = true
		}
	}
	return booking
}

func (s *Store) SaveSeries(_ context.Context, series port.Series, bookings []port.Booking) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	clashed := []string{}
	for _, booking := range bookings {
		if err := s.insert(booking); err != nil {
			clashed = append(clashed, booking.ID)
		}
	}
	if len(clashed) == len(bookings) {
		return clashed, schedule.ErrNoFreeDates
	}
	s.series = append(s.series, series)
	return clashed, nil
}

func (s *Store) SeriesBookings(_ context.Context, centerID, seriesID string) ([]port.Booking, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []port.Booking{}
	for _, booking := range s.bookings {
		if booking.FitnessCenterID == centerID && booking.SeriesID == seriesID {
			out = append(out, s.named(booking))
		}
	}
	return out, nil
}

func (s *Store) SetComing(_ context.Context, centerID, bookingID string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.bookingAt(centerID, bookingID)
	if i < 0 {
		return user.ErrNotFound
	}
	if s.bookings[i].Status != string(schedule.StatusConfirmed) {
		return schedule.ErrStatusChanged
	}
	if s.bookings[i].ComingAt.IsZero() {
		s.bookings[i].ComingAt = at
	}
	return nil
}

func (s *Store) MoveBooking(_ context.Context, centerID, bookingID string, start, end time.Time) error {
	return s.changeHour(centerID, bookingID, func(booking *port.Booking) error {
		if booking.Status != string(schedule.StatusRequested) {
			return schedule.ErrStatusChanged
		}
		if s.taken(booking.TrainerUserID, booking.ID, start, end) {
			return schedule.ErrHourBooked
		}
		booking.StartsAt, booking.EndsAt = start, end
		return nil
	})
}

func (s *Store) AskMove(_ context.Context, centerID, bookingID string, start, end, expires time.Time) error {
	return s.changeHour(centerID, bookingID, func(booking *port.Booking) error {
		switch {
		case booking.Status != string(schedule.StatusConfirmed):
			return schedule.ErrStatusChanged
		case s.taken(booking.TrainerUserID, booking.ID, start, end):
			return schedule.ErrHourBooked
		case s.waiting(*booking) != nil:
			return schedule.ErrMoveWaiting
		}
		booking.Move = &port.PendingMove{StartsAt: start, EndsAt: end, ExpiresAt: expires, AskedAt: s.now()}
		return nil
	})
}

func (s *Store) ConfirmMove(_ context.Context, centerID, bookingID string) error {
	return s.changeHour(centerID, bookingID, func(booking *port.Booking) error {
		move := s.waiting(*booking)
		if move == nil || booking.Status != string(schedule.StatusConfirmed) {
			return schedule.ErrMoveClosed
		}
		booking.StartsAt, booking.EndsAt = move.StartsAt, move.EndsAt
		booking.ComingAt, booking.Move = time.Time{}, nil
		return nil
	})
}

func (s *Store) DropMove(_ context.Context, centerID, bookingID string) error {
	return s.changeHour(centerID, bookingID, func(booking *port.Booking) error {
		if s.waiting(*booking) == nil {
			return schedule.ErrMoveClosed
		}
		booking.Move = nil
		return nil
	})
}

func (s *Store) changeHour(centerID, bookingID string, change func(booking *port.Booking) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := s.bookingAt(centerID, bookingID)
	if i < 0 {
		return user.ErrNotFound
	}
	return change(&s.bookings[i])
}

// Atomic runs the work without a rollback. Only Postgres can undo it.
func (s *Store) Atomic(ctx context.Context, work func(ctx context.Context) error) error {
	return work(ctx)
}

func (s *Store) HoldTrainer(context.Context, string) error { return nil }

func (s *Store) GiveTo(_ context.Context, centerID, bookingID, trainerID, coverFor string) error {
	return s.changeHour(centerID, bookingID, func(booking *port.Booking) error {
		if !schedule.HoldsSlot(schedule.Status(booking.Status)) {
			return schedule.ErrStatusChanged
		}
		if s.taken(trainerID, booking.ID, booking.StartsAt, booking.EndsAt) {
			return schedule.ErrHourBooked
		}
		if booking.TrainerUserID != trainerID {
			booking.ComingAt, booking.Consent, booking.Move = time.Time{}, nil, nil
		}
		booking.TrainerUserID, booking.CoverFor = trainerID, coverFor
		return nil
	})
}

func (s *Store) SetConsent(_ context.Context, centerID, bookingID string, share bool) error {
	return s.changeHour(centerID, bookingID, func(booking *port.Booking) error {
		if booking.Status != string(schedule.StatusConfirmed) || booking.CoverFor == "" {
			return schedule.ErrStatusChanged
		}
		booking.Consent = &share
		return nil
	})
}

func (s *Store) OpenOf(_ context.Context, centerID, trainerID string, after time.Time) ([]port.Booking, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []port.Booking{}
	for _, booking := range s.bookings {
		theirs := booking.TrainerUserID == trainerID || booking.CoverFor == trainerID
		if booking.FitnessCenterID == centerID && theirs && schedule.HoldsSlot(schedule.Status(booking.Status)) && booking.EndsAt.After(after) {
			out = append(out, s.named(booking))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartsAt.Before(out[j].StartsAt) })
	return out, nil
}

func (s *Store) ClearHours(ctx context.Context, centerID, trainerID string) error {
	return s.ReplaceRules(ctx, centerID, "", trainerID, nil)
}

func (s *Store) GiveSeries(_ context.Context, centerID, clientID, fromTrainerID, toTrainerID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, series := range s.series {
		if series.FitnessCenterID == centerID && series.ClientUserID == clientID && series.TrainerUserID == fromTrainerID {
			s.series[i].TrainerUserID = toTrainerID
		}
	}
	return nil
}

func (s *Store) AddAudit(_ context.Context, centerID string, event port.AuditEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.audits = append(s.audits, auditEvent{CenterID: centerID, ActorID: event.ActorID, Action: event.Action, Entity: event.EntityType, EntityID: event.EntityID})
	return nil
}

func (s *Store) SaveSeriesSkip(_ context.Context, centerID, branchID, seriesID, occurrence string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.skips = append(s.skips, occurrence+"|"+seriesID)
	return nil
}

func (s *Store) AddNotification(_ context.Context, notice port.Notification) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if notice.CreatedAt.IsZero() {
		notice.CreatedAt = time.Now().UTC()
	}
	s.notices = append(s.notices, notice)
	return nil
}

func (s *Store) ListNotifications(_ context.Context, centerID, userID string) ([]port.Notification, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []port.Notification{}
	for _, notice := range s.notices {
		if notice.FitnessCenterID == centerID && notice.UserID == userID {
			out = append(out, notice)
		}
	}
	return out, nil
}

func (s *Store) ReadNotification(_ context.Context, centerID, userID, noticeID string) (port.Notification, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, notice := range s.notices {
		if notice.ID == noticeID && notice.FitnessCenterID == centerID && notice.UserID == userID {
			notice.Read = true
			s.notices[i] = notice
			return notice, nil
		}
	}
	return port.Notification{}, user.ErrNotFound
}

func (s *Store) SaveLog(_ context.Context, log port.SessionLog, seen time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	at := s.bookingAt(log.FitnessCenterID, log.BookingID)
	if at < 0 {
		return user.ErrNotFound
	}
	booking := s.bookings[at]
	old := slices.IndexFunc(s.logs, func(saved port.SessionLog) bool { return saved.BookingID == log.BookingID })
	var stored time.Time
	if old >= 0 {
		stored = s.logs[old].UpdatedAt
	}
	if err := schedule.CanWriteLog(schedule.Status(booking.Status), old >= 0); err != nil {
		return err
	}
	if err := schedule.CheckLogVersion(old >= 0, stored, seen); err != nil {
		return err
	}
	log.BranchID = booking.BranchID
	if log.UpdatedAt.IsZero() {
		log.UpdatedAt = time.Now().UTC()
	}
	if old >= 0 {
		log.ID = s.logs[old].ID
		s.logs[old] = log
	} else {
		s.logs = append(s.logs, log)
	}
	s.setStatus(at, schedule.StatusCompleted)
	if old < 0 {
		s.finish(at, booking.TrainerUserID, schedule.Outcome{Status: schedule.StatusCompleted, Counts: true})
	}
	s.audits = append(s.audits, auditEvent{
		ID: log.ID, CenterID: log.FitnessCenterID, ActorID: booking.TrainerUserID,
		Action: "session_log", Entity: "session_log", EntityID: log.ID,
	})
	return nil
}

func (s *Store) FindLog(_ context.Context, centerID, bookingID string) (port.SessionLog, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, log := range s.logs {
		if log.FitnessCenterID == centerID && log.BookingID == bookingID {
			return log, nil
		}
	}
	return port.SessionLog{}, user.ErrNotFound
}

func (s *Store) AssignedClients(_ context.Context, centerID, trainerID string) ([]port.AssignedClient, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []port.AssignedClient{}
	for _, assignment := range s.assignments {
		if assignment.FitnessCenterID != centerID || assignment.TrainerUserID != trainerID {
			continue
		}
		name := assignment.ClientUserID
		if account, ok := s.users[assignment.ClientUserID]; ok {
			name = account.DisplayName
		}
		out = append(out, port.AssignedClient{UserID: assignment.ClientUserID, DisplayName: name})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DisplayName < out[j].DisplayName })
	return out, nil
}

func (s *Store) ListAudits(_ context.Context, centerID string) ([]port.AuditEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []port.AuditEvent{}
	for _, event := range s.audits {
		if event.CenterID == centerID {
			out = append(out, port.AuditEvent{
				ActorID: event.ActorID, Action: event.Action, EntityType: event.Entity, EntityID: event.EntityID,
			})
		}
	}
	return out, nil
}
