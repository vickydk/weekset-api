package httpadapter

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestACrashHoldsOnlyWhereItHappened(t *testing.T) {
	good := crashBody{Type: "StateError", Frames: []string{"package:weekset/app.dart 12:3"}, Version: "1.0.0+1", Platform: "ios"}
	assert.NoError(t, good.Validate())
	typed := good
	typed.Frames = []string{"Maya left knee, 60 kg"}
	assert.Error(t, typed.Validate())
	named := good
	named.Type = "maya@harbor.club"
	assert.Error(t, named.Validate())
}
