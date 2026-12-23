package training

import "time"

// Set is one measured set of a finished session.
type Set struct {
	BookingID string
	StartsAt  time.Time
	Key       string
	Name      string
	Reps      int
	Load      Load
}

// Point is the heaviest set of one exercise in one session.
type Point struct {
	BookingID string
	StartsAt  time.Time
	Load      Load
	Reps      int
}

// Exercise is how one movement changed. Points are oldest first, and Name is
// the newest spelling.
type Exercise struct {
	Key    string
	Name   string
	Best   Load
	Points []Point
}

// Last is the newest point.
func (e Exercise) Last() Point { return e.Points[len(e.Points)-1] }

// Progress groups sets by exercise. The sets are ordered by session, oldest
// first. Exercises come back in the order they first appeared.
func Progress(sets []Set) []Exercise {
	out := []Exercise{}
	at := map[string]int{}
	for _, set := range sets {
		i, ok := at[set.Key]
		if !ok {
			i = len(out)
			at[set.Key] = i
			out = append(out, Exercise{Key: set.Key})
		}
		exercise := &out[i]
		exercise.Name = set.Name
		exercise.Best = max(exercise.Best, set.Load)
		point := Point{BookingID: set.BookingID, StartsAt: set.StartsAt, Load: set.Load, Reps: set.Reps}
		last := len(exercise.Points) - 1
		if last < 0 || exercise.Points[last].BookingID != set.BookingID {
			exercise.Points = append(exercise.Points, point)
			continue
		}
		top := exercise.Points[last]
		if point.Load > top.Load || point.Load == top.Load && point.Reps > top.Reps {
			exercise.Points[last] = point
		}
	}
	return out
}
