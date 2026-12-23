package push

import (
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestAnAlertFollowsTheChoice(t *testing.T) {
	assert.Equal(t, "A client asked for a session.", Text("requested", "en", DefaultSettings))
	assert.Equal(t, "Klien meminta sesi.", Text("requested", "id", DefaultSettings))
	assert.Empty(t, Text("requested", "en", Settings{Changes: true}))
	assert.NotEmpty(t, Text("confirmed", "en", Settings{Changes: true}))
	assert.Empty(t, Text("confirmed", "en", Settings{Requests: true}))
}

func TestAPrivateNoticeStaysInTheApp(t *testing.T) {
	for _, kind := range []string{"balance_low", "balance_until", "balance_reported", "waived", "no_show", "completed", "solo_finished", "cover_answered"} {
		assert.Empty(t, Text(kind, "en", DefaultSettings), kind)
	}
}

func TestEveryAlertHasBothLanguagesAndNoDetail(t *testing.T) {
	private := regexp.MustCompile(`(?i)balance|sisa|kg|limit|injur|cedera|note|catatan|\d|%`)
	for kind, words := range alerts {
		assert.NotEmpty(t, words.en, kind)
		assert.NotEmpty(t, words.id, kind)
		assert.NotRegexp(t, private, words.en+words.id, kind)
	}
}
