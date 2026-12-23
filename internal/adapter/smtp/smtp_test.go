package smtp

import (
	"bufio"
	"context"
	"crypto/tls"
	"net"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// server speaks enough SMTP for one message. Without tls it offers no STARTTLS.
func server(t *testing.T, secure bool) (*Mailer, chan string) {
	t.Helper()
	borrowed := httptest.NewTLSServer(nil)
	cert := borrowed.TLS.Certificates[0]
	borrowed.Close()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { listener.Close() })
	got := make(chan string, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		reader := bufio.NewReader(conn)
		say := func(line string) { _, _ = conn.Write([]byte(line + "\r\n")) }
		say("220 ready")
		var message strings.Builder
		data := false
		for {
			line, err := reader.ReadString('\n')
			if err != nil {
				return
			}
			line = strings.TrimRight(line, "\r\n")
			switch {
			case data && line == ".":
				data = false
				got <- message.String()
				say("250 ok")
			case data:
				message.WriteString(line + "\n")
			case strings.HasPrefix(line, "EHLO") && secure:
				say("250-hi")
				say("250 STARTTLS")
			case line == "STARTTLS" && secure:
				say("220 go")
				conn = tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{cert}})
				reader = bufio.NewReader(conn)
			case line == "DATA":
				data = true
				say("354 go")
			case line == "STARTTLS":
				say("502 no")
			case line == "QUIT":
				say("221 bye")
				return
			default:
				say("250 ok")
			}
		}
	}()
	mailer, err := New(Config{Host: "mail.weekset.test", Port: "587", From: "Weekset <hello@weekset.test>", ResetURL: "https://weekset.test/r"})
	require.NoError(t, err)
	mailer.dial = func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, listener.Addr().String())
	}
	mailer.tls = &tls.Config{InsecureSkipVerify: true} // the fake server's certificate
	return mailer, got
}

func TestTheCodeArrivesInBothLanguages(t *testing.T) {
	mailer, got := server(t, true)
	require.NoError(t, mailer.SendPasswordReset(context.Background(), "maya@weekset.test", "secret-code"))
	message := <-got
	assert.Contains(t, message, "secret-code")
	assert.Contains(t, message, "https://weekset.test/r?token=secret-code")
	assert.Contains(t, message, "kata sandi baru")
}

func TestNoCodeTravelsWithoutTLS(t *testing.T) {
	mailer, got := server(t, false)
	err := mailer.SendPasswordReset(context.Background(), "maya@weekset.test", "secret-code")
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "maya")
	assert.Empty(t, got)
}

func TestAHeaderCannotBeInjected(t *testing.T) {
	mailer, _ := server(t, true)
	assert.Error(t, mailer.SendPasswordReset(context.Background(), "maya@weekset.test\r\nBcc: all@weekset.test", "x"))
	_, err := New(Config{Host: "mail.weekset.test", Port: "587"})
	assert.Error(t, err)
}
