package fcm

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/vickydk/weekset-api/internal/port"
)

// firebase is a fake push service that answers status and body.
func firebase(t *testing.T, status int, body string) (*Sender, *[]map[string]any, *int) {
	t.Helper()
	sent, logins := []map[string]any{}, 0
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, _ *http.Request) {
		logins++
		_, _ = w.Write([]byte(`{"access_token":"short","expires_in":3600}`))
	})
	mux.HandleFunc("/v1/projects/weekset/messages:send", func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "Bearer short", r.Header.Get("Authorization"))
		var message map[string]any
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&message))
		sent = append(sent, message)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	raw, err := json.Marshal(map[string]string{
		"project_id": "weekset", "client_email": "push@weekset.test", "token_uri": server.URL + "/token",
		"private_key": string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})),
	})
	require.NoError(t, err)
	sender, err := New(raw)
	require.NoError(t, err)
	sender.baseURL = server.URL
	return sender, &sent, &logins
}

func TestSendReusesOneSignIn(t *testing.T) {
	sender, sent, logins := firebase(t, http.StatusOK, `{}`)
	message := port.PushMessage{Token: "phone", Body: "Your session is confirmed.", Kind: "confirmed", BookingID: "booking"}
	require.NoError(t, sender.Send(context.Background(), message))
	require.NoError(t, sender.Send(context.Background(), message))
	assert.Len(t, *sent, 2)
	assert.Equal(t, 1, *logins)
}

func TestSendTellsADeadTokenFromABusyService(t *testing.T) {
	sender, _, _ := firebase(t, http.StatusNotFound, `{"error":{"details":[{"errorCode":"UNREGISTERED"}]}}`)
	assert.ErrorIs(t, sender.Send(context.Background(), port.PushMessage{Token: "phone"}), port.ErrPushRejected)
	sender, _, _ = firebase(t, http.StatusServiceUnavailable, `{}`)
	err := sender.Send(context.Background(), port.PushMessage{Token: "phone"})
	require.Error(t, err)
	assert.NotErrorIs(t, err, port.ErrPushRejected)
	assert.NotContains(t, err.Error(), "phone")
}

func TestABrokenServiceAccountIsRefused(t *testing.T) {
	_, err := New([]byte(`{"project_id":"weekset"}`))
	assert.Error(t, err)
}
