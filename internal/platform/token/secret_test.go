package token

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestOnlyDevelopmentRunsWithoutAPrivateSecret(t *testing.T) {
	long := strings.Repeat("k", 32)
	for name, tc := range map[string]struct {
		env, value, want string
		err              error
	}{
		"development without one":  {"development", "", DevelopmentSecret, nil},
		"development with its own": {"development", "short", "short", nil},
		"production without one":   {"production", "", "", ErrSecret},
		"production, the default":  {"production", DevelopmentSecret, "", ErrSecret},
		"production, short":        {"production", long[:31], "", ErrSecret},
		"production, private":      {"production", long, long, nil},
		"no environment named":     {"", "", "", ErrSecret},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := Secret(tc.env, tc.value)
			assert.ErrorIs(t, err, tc.err)
			assert.Equal(t, tc.want, got)
		})
	}
}
