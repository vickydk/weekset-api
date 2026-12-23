// Package fcm sends alerts through Firebase Cloud Messaging, which also hands
// them to Apple. Weekset uses Firebase for this and nothing else.
package fcm

import (
	"bytes"
	"context"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/vickydk/weekset-api/internal/port"
)

const scope = "https://www.googleapis.com/auth/firebase.messaging"

// Off is the sender without a Firebase project. The in-app notice stays.
type Off struct{}

// Send drops the alert.
func (Off) Send(context.Context, port.PushMessage) error { return nil }

// Sender holds one service account and its short access token.
type Sender struct {
	account serviceAccount
	key     *rsa.PrivateKey
	client  *http.Client
	baseURL string

	mu      sync.Mutex
	access  string
	expires time.Time
}

type serviceAccount struct {
	ProjectID   string `json:"project_id"`
	ClientEmail string `json:"client_email"`
	PrivateKey  string `json:"private_key"`
	TokenURI    string `json:"token_uri"`
}

// New reads the JSON key of a Firebase service account.
func New(raw []byte) (*Sender, error) {
	var account serviceAccount
	if err := json.Unmarshal(raw, &account); err != nil {
		return nil, errors.New("the Firebase service account is not valid JSON")
	}
	key, err := jwt.ParseRSAPrivateKeyFromPEM([]byte(account.PrivateKey))
	if err != nil || account.ProjectID == "" || account.ClientEmail == "" || account.TokenURI == "" {
		return nil, errors.New("the Firebase service account is not complete")
	}
	return &Sender{
		account: account, key: key, client: &http.Client{Timeout: 10 * time.Second}, baseURL: "https://fcm.googleapis.com",
	}, nil
}

// Send delivers one alert. An error never holds the token or the answer's text.
func (s *Sender) Send(ctx context.Context, message port.PushMessage) error {
	access, err := s.token(ctx)
	if err != nil {
		return err
	}
	body, err := json.Marshal(map[string]any{"message": map[string]any{
		"token":        message.Token,
		"notification": map[string]string{"title": "Weekset", "body": message.Body},
		"data": map[string]string{
			"kind": message.Kind, "booking_id": message.BookingID, "fitness_center_id": message.FitnessCenterID,
		},
		"android": map[string]any{"priority": "HIGH"},
		"apns":    map[string]any{"payload": map[string]any{"aps": map[string]any{"sound": "default", "content-available": 1}}},
	}})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		s.baseURL+"/v1/projects/"+url.PathEscape(s.account.ProjectID)+"/messages:send", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+access)
	req.Header.Set("Content-Type", "application/json")
	status, answer, err := s.do(req)
	if err != nil {
		return err
	}
	switch {
	case status == http.StatusOK:
		return nil
	case strings.Contains(string(answer), "UNREGISTERED") || strings.Contains(string(answer), "SENDER_ID_MISMATCH"):
		return port.ErrPushRejected
	default:
		return fmt.Errorf("push service answered %d", status)
	}
}

// token renews the access token a minute before it ends.
func (s *Sender) token(ctx context.Context) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if s.access != "" && now.Before(s.expires.Add(-time.Minute)) {
		return s.access, nil
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
		"iss": s.account.ClientEmail, "scope": scope, "aud": s.account.TokenURI, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
	}).SignedString(s.key)
	if err != nil {
		return "", errors.New("sign the Firebase request")
	}
	form := url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {signed}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.account.TokenURI, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	status, answer, err := s.do(req)
	if err != nil {
		return "", err
	}
	var found struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if status != http.StatusOK || json.Unmarshal(answer, &found) != nil || found.AccessToken == "" {
		return "", fmt.Errorf("push sign-in answered %d", status)
	}
	s.access, s.expires = found.AccessToken, now.Add(time.Duration(found.ExpiresIn)*time.Second)
	return s.access, nil
}

func (s *Sender) do(req *http.Request) (int, []byte, error) {
	res, err := s.client.Do(req)
	if err != nil {
		return 0, nil, errors.New("push service is not reachable")
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 1<<16))
	return res.StatusCode, body, err
}
