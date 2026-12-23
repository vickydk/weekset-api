package training

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestACommaAndADotAreTheSameLoad(t *testing.T) {
	for value, want := range map[string]string{
		"47,5": "47.5", "47.5": "47.5", " 47.50 ": "47.5", "0": "0", "100": "100", "2.05": "2.05", "999.99": "999.99", "007": "7",
	} {
		load, err := ParseLoad(value)
		require.NoError(t, err, value)
		assert.Equal(t, want, load.String(), value)
	}
	for _, value := range []string{"", "heavy", "-5", "1000", "47.555", "4 7", ".5", "1e3", "NaN", "5."} {
		_, err := ParseLoad(value)
		assert.ErrorIs(t, err, ErrLoad, value)
	}
}

func TestProgressComparesNumbersAndJoinsSpellings(t *testing.T) {
	got := Progress([]Set{
		{SessionID: "a", Key: Key("Squat"), Name: "Squat", Reps: 5, Load: 900},
		{SessionID: "a", Key: Key("row"), Name: "row", Reps: 12, Load: 3000},
		{SessionID: "b", Key: Key("  squat "), Name: "squat", Reps: 5, Load: 1000},
		{SessionID: "b", Key: Key("SQUAT"), Name: "squat", Reps: 8, Load: 1000},
		{SessionID: "c", Key: Key("squat"), Name: "squat", Reps: 5, Load: 800},
	})
	require.Len(t, got, 2)
	squat := got[0]
	assert.Equal(t, "squat", squat.Name)
	assert.Equal(t, "10", squat.Best.String(), "10 kg is more than 9 kg")
	require.Len(t, squat.Points, 3)
	assert.Equal(t, 8, squat.Points[1].Reps, "the same load with more reps is the better set")
	assert.Equal(t, "8", squat.Last().Load.String())
	assert.Empty(t, Progress(nil))
}
