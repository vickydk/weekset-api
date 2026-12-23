// Package smtp sends the password reset email through any provider that speaks
// SMTP over TLS.
package smtp

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/smtp"
	"strings"
	"time"
)

const timeout = 15 * time.Second

// Config is one provider account.
type Config struct {
	Host     string
	Port     string
	Username string
	Password string
	From     string
	// ResetURL is the page that opens the app with the code. It can be empty.
	ResetURL string
}

// Mailer sends plain text.
type Mailer struct {
	config Config
	from   string
	dial   func(ctx context.Context, network, address string) (net.Conn, error)
	tls    *tls.Config
}

// New checks the settings, so a bad address stops the start and not a reset.
func New(config Config) (*Mailer, error) {
	from, err := mail.ParseAddress(config.From)
	if config.Host == "" || config.Port == "" || err != nil {
		return nil, errors.New("SMTP_HOST, SMTP_PORT and MAIL_FROM must be set")
	}
	dialer := &net.Dialer{Timeout: timeout}
	return &Mailer{config: config, from: from.Address, dial: dialer.DialContext, tls: &tls.Config{ServerName: config.Host}}, nil
}

// SendPasswordReset sends the code in both languages. An error holds neither the
// address nor the code.
func (m *Mailer) SendPasswordReset(ctx context.Context, email, token string) error {
	to, err := mail.ParseAddress(email)
	if err != nil {
		return errors.New("the address is not valid")
	}
	if err := m.send(ctx, to.Address, m.message(to.Address, token)); err != nil {
		return errors.New("the mail server did not take the message")
	}
	return nil
}

func (m *Mailer) message(to, token string) string {
	code := token
	if m.config.ResetURL != "" {
		code += "\r\n\r\n" + m.config.ResetURL + "?token=" + token
	}
	return strings.Join([]string{
		"From: " + m.config.From,
		"To: " + to,
		"Subject: Weekset: new password / kata sandi baru",
		"Date: " + time.Now().UTC().Format(time.RFC1123Z),
		"MIME-Version: 1.0",
		"Content-Type: text/plain; charset=utf-8",
		"",
		"Use this code in Weekset to choose a new password. It works once, for 24 hours.",
		"Pakai kode ini di Weekset untuk membuat kata sandi baru. Berlaku sekali, selama 24 jam.",
		"",
		code,
		"",
		"You did not ask for this? Then you can ignore this email.",
		"Tidak memintanya? Abaikan email ini.",
		"",
	}, "\r\n")
}

func (m *Mailer) send(ctx context.Context, to, message string) error {
	conn, err := m.dial(ctx, "tcp", net.JoinHostPort(m.config.Host, m.config.Port))
	if err != nil {
		return err
	}
	defer conn.Close()
	if err := conn.SetDeadline(time.Now().Add(timeout)); err != nil {
		return err
	}
	if m.config.Port == "465" {
		conn = tls.Client(conn, m.tls)
	}
	client, err := smtp.NewClient(conn, m.config.Host)
	if err != nil {
		return err
	}
	defer client.Close()
	if m.config.Port != "465" {
		// Without TLS the code would travel in the open, so there is no fallback.
		if err := client.StartTLS(m.tls); err != nil {
			return fmt.Errorf("start tls: %w", err)
		}
	}
	if m.config.Username != "" {
		if err := client.Auth(smtp.PlainAuth("", m.config.Username, m.config.Password, m.config.Host)); err != nil {
			return err
		}
	}
	if err := client.Mail(m.from); err != nil {
		return err
	}
	if err := client.Rcpt(to); err != nil {
		return err
	}
	body, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := body.Write([]byte(message)); err != nil {
		return err
	}
	if err := body.Close(); err != nil {
		return err
	}
	return client.Quit()
}
