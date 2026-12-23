// Package firebaseauth checks Firebase ID tokens with Google's public keys. It
// needs the project id and no secret.
package firebaseauth

import (
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

const (
	keysURL = "https://www.googleapis.com/robot/v1/metadata/x509/securetoken@system.gserviceaccount.com"
	issuer  = "https://securetoken.google.com/"
	// clockSkew forgives a server clock that is a little off.
	clockSkew = 30 * time.Second
	// askAgain keeps made-up key ids from turning into requests to Google.
	askAgain = time.Minute
)

// ErrNoProject stops a deployed API that nobody could sign in to.
var ErrNoProject = errors.New("FIREBASE_PROJECT_ID must be set")

// ErrEmulator stops a deployed API that would accept unsigned tokens.
var ErrEmulator = errors.New("FIREBASE_AUTH_EMULATOR_HOST works only with APP_ENV=development")

// New chooses the check for this environment. The Firebase emulator does not
// sign its tokens, so only development may use it.
func New(env, projectID, emulatorHost string) (port.TokenVerifier, error) {
	if emulatorHost != "" && env != "development" {
		return nil, ErrEmulator
	}
	if projectID == "" {
		if env != "development" {
			return nil, ErrNoProject
		}
		return Off{}, nil
	}
	return &Verifier{
		projectID: projectID, unsigned: emulatorHost != "",
		client: &http.Client{Timeout: 10 * time.Second}, url: keysURL, now: time.Now,
	}, nil
}

// Off refuses everybody. The health checks still work.
type Off struct{}

// Verify refuses the token.
func (Off) Verify(context.Context, string) (port.Identity, error) {
	return port.Identity{}, user.ErrUnauthorized
}

// Verifier keeps Google's keys until Google says that they are old.
type Verifier struct {
	projectID string
	unsigned  bool
	client    *http.Client
	url       string
	now       func() time.Time

	mu      sync.Mutex
	keys    map[string]*rsa.PublicKey
	expires time.Time
	asked   time.Time
}

type claims struct {
	jwt.RegisteredClaims
	AuthTime      int64  `json:"auth_time"`
	Email         string `json:"email"`
	EmailVerified bool   `json:"email_verified"`
}

// Verify checks the signature, the project, and the time.
func (v *Verifier) Verify(ctx context.Context, idToken string) (port.Identity, error) {
	method := jwt.SigningMethodRS256.Alg()
	if v.unsigned {
		method = jwt.SigningMethodNone.Alg()
	}
	var found claims
	_, err := jwt.ParseWithClaims(idToken, &found, func(token *jwt.Token) (any, error) {
		if v.unsigned {
			return jwt.UnsafeAllowNoneSignatureType, nil
		}
		kid, _ := token.Header["kid"].(string)
		return v.key(ctx, kid)
	},
		jwt.WithValidMethods([]string{method}),
		jwt.WithIssuer(issuer+v.projectID),
		jwt.WithAudience(v.projectID),
		jwt.WithExpirationRequired(),
		jwt.WithIssuedAt(),
		jwt.WithLeeway(clockSkew),
		jwt.WithTimeFunc(v.now),
	)
	if errors.Is(err, user.ErrSignInUnavailable) {
		return port.Identity{}, user.ErrSignInUnavailable
	}
	signedIn := time.Unix(found.AuthTime, 0)
	if err != nil || found.Subject == "" || len(found.Subject) > 128 || found.AuthTime == 0 || signedIn.After(v.now().Add(clockSkew)) {
		return port.Identity{}, user.ErrUnauthorized
	}
	return port.Identity{FirebaseID: found.Subject, Email: found.Email, EmailVerified: found.EmailVerified}, nil
}

// key returns one of Google's current keys. Requests that need new keys at the
// same time wait for one answer.
func (v *Verifier) key(ctx context.Context, kid string) (*rsa.PublicKey, error) {
	if kid == "" {
		return nil, user.ErrUnauthorized
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	now := v.now()
	fresh := now.Before(v.expires)
	if key, ok := v.keys[kid]; ok && fresh {
		return key, nil
	}
	if fresh && now.Before(v.asked.Add(askAgain)) {
		return nil, user.ErrUnauthorized
	}
	// Another request leaving early must not cancel this for everybody.
	keys, life, err := v.fetch(context.WithoutCancel(ctx))
	if err != nil {
		return nil, user.ErrSignInUnavailable
	}
	v.keys, v.expires, v.asked = keys, now.Add(life), now
	if key, ok := keys[kid]; ok {
		return key, nil
	}
	return nil, user.ErrUnauthorized
}

func (v *Verifier) fetch(ctx context.Context) (map[string]*rsa.PublicKey, time.Duration, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.url, nil)
	if err != nil {
		return nil, 0, err
	}
	res, err := v.client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, 0, errors.New("the key server did not answer")
	}
	var certificates map[string]string
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<18)).Decode(&certificates); err != nil {
		return nil, 0, err
	}
	keys := make(map[string]*rsa.PublicKey, len(certificates))
	for kid, certificate := range certificates {
		key, err := jwt.ParseRSAPublicKeyFromPEM([]byte(certificate))
		if err != nil {
			return nil, 0, err
		}
		keys[kid] = key
	}
	if len(keys) == 0 {
		return nil, 0, errors.New("the key server sent no key")
	}
	return keys, maxAge(res.Header.Get("Cache-Control")), nil
}

// maxAge is how long the answer may be kept. Without a hint it is an hour.
func maxAge(header string) time.Duration {
	for _, part := range strings.Split(header, ",") {
		value, ok := strings.CutPrefix(strings.TrimSpace(part), "max-age=")
		if !ok {
			continue
		}
		if seconds, err := strconv.Atoi(value); err == nil && seconds > 0 {
			return time.Duration(seconds) * time.Second
		}
	}
	return time.Hour
}
