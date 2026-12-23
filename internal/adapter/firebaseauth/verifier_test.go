package firebaseauth

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vickydk/weekset-api/internal/domain/user"
	"github.com/vickydk/weekset-api/internal/port"
)

const project = "weekset-test"

var now = time.Date(2026, 12, 24, 1, 0, 0, 0, time.UTC)

func TestAGoodTokenNamesThePerson(t *testing.T) {
	google := newGoogle(t)
	person, err := google.verifier().Verify(context.Background(), google.sign(t, good()))
	require.NoError(t, err)
	assert.Equal(t, port.Identity{FirebaseID: "fb-maya", Email: "maya@harbor.club", EmailVerified: true}, person)
}

func TestAFalseTokenIsRefused(t *testing.T) {
	google, stranger := newGoogle(t), newGoogle(t)
	change := func(key string, value any) jwt.MapClaims {
		claims := good()
		claims[key] = value
		return claims
	}
	unsigned, err := jwt.NewWithClaims(jwt.SigningMethodNone, good()).SignedString(jwt.UnsafeAllowNoneSignatureType)
	require.NoError(t, err)
	symmetric, err := jwt.NewWithClaims(jwt.SigningMethodHS256, good()).SignedString([]byte("guess"))
	require.NoError(t, err)
	for name, token := range map[string]string{
		"nothing":                 "",
		"not a token":             "maya",
		"no signature":            unsigned,
		"a shared secret":         symmetric,
		"another key":             stranger.sign(t, good()),
		"another project":         google.sign(t, change("aud", "other")),
		"another issuer":          google.sign(t, change("iss", issuer+"other")),
		"ended":                   google.sign(t, change("exp", now.Add(-time.Minute).Unix())),
		"no end":                  google.sign(t, change("exp", nil)),
		"written in the future":   google.sign(t, change("iat", now.Add(time.Hour).Unix())),
		"signed in in the future": google.sign(t, change("auth_time", now.Add(time.Hour).Unix())),
		"never signed in":         google.sign(t, change("auth_time", nil)),
		"nobody":                  google.sign(t, change("sub", "")),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := google.verifier().Verify(context.Background(), token)
			assert.ErrorIs(t, err, user.ErrUnauthorized)
		})
	}
}

func TestKeysAreKeptAndRenewed(t *testing.T) {
	google := newGoogle(t)
	verifier := google.verifier()
	clock := now
	verifier.now = func() time.Time { return clock }
	check := func() error {
		claims := good()
		claims["exp"] = clock.Add(time.Hour).Unix()
		_, err := verifier.Verify(context.Background(), google.sign(t, claims))
		return err
	}
	require.NoError(t, check())
	require.NoError(t, check())
	assert.Equal(t, 1, google.asked, "the keys are kept")

	google.kid = "made-up"
	google.published = "other"
	assert.ErrorIs(t, check(), user.ErrUnauthorized)
	assert.Equal(t, 1, google.asked, "an unknown key id does not ask Google each time")

	clock = clock.Add(2 * time.Minute)
	google.published = "made-up"
	require.NoError(t, check(), "a new key works before the old answer ends")
	assert.Equal(t, 2, google.asked)

	clock = clock.Add(2 * time.Hour)
	google.down = true
	assert.ErrorIs(t, check(), user.ErrSignInUnavailable, "no answer is not a false token")
}

func TestOnlyDevelopmentAcceptsTheEmulator(t *testing.T) {
	for _, env := range []string{"", "production", "pilot"} {
		_, err := New(env, project, "localhost:9099")
		assert.ErrorIs(t, err, ErrEmulator, env)
		_, err = New(env, "", "")
		assert.ErrorIs(t, err, ErrNoProject, env)
	}
	off, err := New("development", "", "")
	require.NoError(t, err)
	_, err = off.Verify(context.Background(), "x")
	assert.ErrorIs(t, err, user.ErrUnauthorized)

	made, err := New("development", project, "localhost:9099")
	require.NoError(t, err)
	made.(*Verifier).now = func() time.Time { return now }
	unsigned, err := jwt.NewWithClaims(jwt.SigningMethodNone, good()).SignedString(jwt.UnsafeAllowNoneSignatureType)
	require.NoError(t, err)
	person, err := made.Verify(context.Background(), unsigned)
	require.NoError(t, err)
	assert.Equal(t, "fb-maya", person.FirebaseID)
}

func good() jwt.MapClaims {
	return jwt.MapClaims{
		"iss": issuer + project, "aud": project, "sub": "fb-maya", "email": "maya@harbor.club", "email_verified": true,
		"iat": now.Add(-time.Minute).Unix(), "auth_time": now.Add(-time.Hour).Unix(), "exp": now.Add(time.Hour).Unix(),
	}
}

// google signs tokens and publishes its certificate.
type google struct {
	key       *rsa.PrivateKey
	kid       string
	published string
	server    *httptest.Server
	asked     int
	down      bool
}

func newGoogle(t *testing.T) *google {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotBefore: now, NotAfter: now.Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	require.NoError(t, err)
	certificate := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	out := &google{key: key, kid: "one", published: "one"}
	out.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		out.asked++
		if out.down {
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=3600, must-revalidate")
		_ = json.NewEncoder(w).Encode(map[string]string{out.published: certificate})
	}))
	t.Cleanup(out.server.Close)
	return out
}

func (g *google) verifier() *Verifier {
	return &Verifier{projectID: project, client: g.server.Client(), url: g.server.URL, now: func() time.Time { return now }}
}

func (g *google) sign(t *testing.T, claims jwt.MapClaims) string {
	t.Helper()
	token := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
	token.Header["kid"] = g.kid
	signed, err := token.SignedString(g.key)
	require.NoError(t, err)
	return signed
}
