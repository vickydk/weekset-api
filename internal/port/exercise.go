package port

import "context"

// Exercise is one library movement. A file or a tip that nobody approved yet is
// nil.
type Exercise struct {
	Slug      string
	Name      string
	LoopURL   *string
	PosterURL *string
	CueEN     *string
	CueID     *string
}

// ExerciseStore reads the library.
type ExerciseStore interface {
	ListExercises(ctx context.Context) ([]Exercise, error)
}
