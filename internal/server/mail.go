package server

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/mail"
	"net/smtp"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const (
	inviteDuration        = 7 * 24 * time.Hour
	passwordResetDuration = time.Hour
	defaultSMTPTimeout    = 15 * time.Second
)

// MailMessage is a plain-text email sent by the server.
type MailMessage struct {
	To      string
	Subject string
	Body    string
}

// Mailer sends transactional emails (invitations and password resets).
type Mailer interface {
	Send(ctx context.Context, msg MailMessage) error
}

// SMTPConfig configures the SMTP mailer via environment variables.
type SMTPConfig struct {
	Host     string
	Port     int
	Username string
	Password string
	From     string
	TLS      string // starttls (default), tls, or none
	Timeout  time.Duration
}

// SMTPMailer sends emails via SMTP with STARTTLS (or implicit TLS).
type SMTPMailer struct {
	host       string
	addr       string
	username   string
	password   string
	fromAddr   string
	fromHeader string
	tlsMode    string
	timeout    time.Duration
}

// NormalizeEmail trims and lowercases an email address and validates it.
func NormalizeEmail(raw string) (string, error) {
	email := strings.ToLower(strings.TrimSpace(raw))
	if email == "" || len(email) > 254 || strings.ContainsAny(email, "\r\n\t <>") {
		return "", errors.New("invalid email address")
	}
	addr, err := mail.ParseAddress(email)
	if err != nil || !strings.EqualFold(addr.Address, email) {
		return "", errors.New("invalid email address")
	}
	at := strings.LastIndexByte(email, '@')
	if at <= 0 || at >= len(email)-1 {
		return "", errors.New("invalid email address")
	}
	return email, nil
}

// NormalizeOptionalEmail allows an empty value and otherwise validates the address.
func NormalizeOptionalEmail(raw string) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", nil
	}
	return NormalizeEmail(raw)
}

// NormalizePublicURL validates the externally reachable base URL used in emails.
func NormalizePublicURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("empty public URL")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", errors.New("invalid public URL")
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("invalid public URL")
	}
	if u.Path != "" && u.Path != "/" {
		return "", errors.New("public URL must not contain a path")
	}
	return strings.TrimRight(u.String(), "/"), nil
}

// NewSMTPMailer validates the SMTP configuration.
func NewSMTPMailer(cfg SMTPConfig) (*SMTPMailer, error) {
	cfg.Host = strings.TrimSpace(cfg.Host)
	if cfg.Host == "" || strings.ContainsAny(cfg.Host, "\r\n\t /") {
		return nil, errors.New("invalid SMTP host")
	}
	if cfg.Port == 0 {
		cfg.Port = 587
	}
	if cfg.Port < 1 || cfg.Port > 65535 {
		return nil, errors.New("invalid SMTP port")
	}
	parsedFrom, err := mail.ParseAddress(strings.TrimSpace(cfg.From))
	if err != nil || parsedFrom.Address == "" {
		return nil, errors.New("invalid SMTP sender address")
	}
	if strings.ContainsAny(cfg.From, "\r\n") {
		return nil, errors.New("invalid SMTP sender address")
	}
	mode := strings.ToLower(strings.TrimSpace(cfg.TLS))
	if mode == "" {
		mode = "starttls"
	}
	switch mode {
	case "starttls":
	case "tls", "ssl":
		mode = "tls"
	case "none":
	default:
		return nil, errors.New("invalid SMTP TLS mode")
	}
	timeout := cfg.Timeout
	if timeout <= 0 {
		timeout = defaultSMTPTimeout
	}
	displayName := parsedFrom.Name
	if displayName == "" {
		displayName = "ScreenTime"
	}
	fromHeader := (&mail.Address{Name: displayName, Address: parsedFrom.Address}).String()
	return &SMTPMailer{
		host:       cfg.Host,
		addr:       net.JoinHostPort(cfg.Host, strconv.Itoa(cfg.Port)),
		username:   cfg.Username,
		password:   cfg.Password,
		fromAddr:   parsedFrom.Address,
		fromHeader: fromHeader,
		tlsMode:    mode,
		timeout:    timeout,
	}, nil
}

// Send delivers a plain-text email using the configured SMTP server.
func (m *SMTPMailer) Send(ctx context.Context, msg MailMessage) error {
	to, err := NormalizeEmail(msg.To)
	if err != nil {
		return err
	}
	if strings.ContainsAny(msg.Subject, "\r\n") {
		return errors.New("invalid email subject")
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	deadline := time.Now().Add(m.timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	dialer := net.Dialer{Timeout: m.timeout}
	conn, err := dialer.DialContext(ctx, "tcp", m.addr)
	if err != nil {
		return fmt.Errorf("SMTP dial %s: %w", m.addr, err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(deadline)

	tlsConfig := &tls.Config{ServerName: m.host, MinVersion: tls.VersionTLS12}
	if m.tlsMode == "tls" {
		tlsConn := tls.Client(conn, tlsConfig)
		if err := tlsConn.HandshakeContext(ctx); err != nil {
			return fmt.Errorf("SMTP TLS handshake: %w", err)
		}
		conn = tlsConn
	}

	client, err := smtp.NewClient(conn, m.host)
	if err != nil {
		return fmt.Errorf("SMTP connect: %w", err)
	}
	defer client.Close()

	if m.tlsMode == "starttls" {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return errors.New("SMTP server does not support STARTTLS")
		}
		if err := client.StartTLS(tlsConfig); err != nil {
			return fmt.Errorf("SMTP STARTTLS: %w", err)
		}
	}
	if m.username != "" {
		auth := smtp.PlainAuth("", m.username, m.password, m.host)
		if err := client.Auth(auth); err != nil {
			return fmt.Errorf("SMTP auth: %w", err)
		}
	}
	if err := client.Mail(m.fromAddr); err != nil {
		return fmt.Errorf("SMTP MAIL FROM: %w", err)
	}
	if err := client.Rcpt(to); err != nil {
		return fmt.Errorf("SMTP RCPT TO: %w", err)
	}
	w, err := client.Data()
	if err != nil {
		return fmt.Errorf("SMTP DATA: %w", err)
	}
	if _, err := w.Write(buildEmailMessage(m.fromHeader, to, msg.Subject, msg.Body)); err != nil {
		_ = w.Close()
		return fmt.Errorf("SMTP write: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("SMTP finish DATA: %w", err)
	}
	// The message is already accepted once DATA finishes; ignore a failing QUIT.
	_ = client.Quit()
	return nil
}

func buildEmailMessage(fromHeader, to, subject, body string) []byte {
	body = strings.ReplaceAll(body, "\r\n", "\n")
	body = strings.ReplaceAll(body, "\r", "\n")
	body = strings.ReplaceAll(body, "\n", "\r\n")
	var b strings.Builder
	_, _ = fmt.Fprintf(&b, "From: %s\r\n", fromHeader)
	_, _ = fmt.Fprintf(&b, "To: %s\r\n", to)
	_, _ = fmt.Fprintf(&b, "Subject: %s\r\n", mime.QEncoding.Encode("UTF-8", subject))
	_, _ = fmt.Fprintf(&b, "Date: %s\r\n", time.Now().UTC().Format(time.RFC1123Z))
	b.WriteString("MIME-Version: 1.0\r\n")
	b.WriteString("Content-Type: text/plain; charset=UTF-8\r\n")
	b.WriteString("Content-Transfer-Encoding: 8bit\r\n")
	b.WriteString("\r\n")
	b.WriteString(body)
	return []byte(b.String())
}

func (s *Server) sendInviteEmail(ctx context.Context, lang string, admin *Admin, rawToken string) error {
	if s.mailer == nil {
		return errors.New("SMTP not configured")
	}
	link := s.publicURL + "/invite/" + url.PathEscape(rawToken)
	return s.mailer.Send(ctx, MailMessage{
		To:      admin.Email,
		Subject: T(lang, "email.invite_subject", admin.Username),
		Body:    T(lang, "email.invite_body", admin.Username, link),
	})
}

func (s *Server) sendPasswordResetEmail(ctx context.Context, lang string, admin *Admin, rawToken string) error {
	if s.mailer == nil {
		return errors.New("SMTP not configured")
	}
	link := s.publicURL + "/reset-password/" + url.PathEscape(rawToken)
	return s.mailer.Send(ctx, MailMessage{
		To:      admin.Email,
		Subject: T(lang, "email.reset_subject"),
		Body:    T(lang, "email.reset_body", admin.Username, link),
	})
}
