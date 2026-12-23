package token

import "errors"

// DevelopmentSecret signs tokens on a laptop. It is public in this repository.
const DevelopmentSecret = "development-only-secret"

const minSecret = 32

// ErrSecret stops a deployed API that anyone could sign tokens for.
var ErrSecret = errors.New("JWT_SECRET must be set to a private value of at least 32 characters")

// Secret checks the signing key for this environment. Only development may run
// without one. An empty APP_ENV is not development.
func Secret(env, value string) (string, error) {
	if env == "development" {
		if value == "" {
			return DevelopmentSecret, nil
		}
		return value, nil
	}
	if len(value) < minSecret || value == DevelopmentSecret {
		return "", ErrSecret
	}
	return value, nil
}
