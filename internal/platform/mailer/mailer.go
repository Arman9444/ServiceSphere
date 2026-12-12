// Package mailer sends transactional email. Business code never sends email
// directly: it enqueues a jobs.JobKind "email.send" job with an EmailJob
// payload (inside its transaction); a worker renders and sends it.
package mailer

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/smtp"
	"strings"
	"text/template"
	"time"
)

// JobKind is the job queue kind for outgoing email.
const JobKind = "email.send"

// EmailJob is the job payload.
type EmailJob struct {
	To       string            `json:"to"`
	Template string            `json:"template"`
	Data     map[string]string `json:"data"`
}

type Message struct {
	To      string
	Subject string
	Body    string
}

type Mailer interface {
	Send(ctx context.Context, m Message) error
	Name() string
}

// ---------- SMTP ----------

type SMTP struct {
	Host, Username, Password, From string
	Port                           int
}

func (s *SMTP) Name() string { return "smtp" }

func (s *SMTP) Send(ctx context.Context, m Message) error {
	addr := fmt.Sprintf("%s:%d", s.Host, s.Port)
	var auth smtp.Auth
	if s.Username != "" {
		auth = smtp.PlainAuth("", s.Username, s.Password, s.Host)
	}
	msg := buildMIME(s.From, m)
	done := make(chan error, 1)
	go func() { done <- smtp.SendMail(addr, auth, extractAddress(s.From), []string{m.To}, msg) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(20 * time.Second):
		return fmt.Errorf("smtp send timeout")
	}
}

func buildMIME(from string, m Message) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "From: %s\r\n", from)
	fmt.Fprintf(&b, "To: %s\r\n", sanitizeHeader(m.To))
	fmt.Fprintf(&b, "Subject: %s\r\n", sanitizeHeader(m.Subject))
	b.WriteString("MIME-Version: 1.0\r\nContent-Type: text/plain; charset=UTF-8\r\n\r\n")
	b.WriteString(strings.ReplaceAll(m.Body, "\n", "\r\n"))
	return b.Bytes()
}

// sanitizeHeader prevents header injection via CR/LF in user-controlled values.
func sanitizeHeader(s string) string {
	return strings.NewReplacer("\r", " ", "\n", " ").Replace(s)
}

func extractAddress(from string) string {
	if i := strings.Index(from, "<"); i >= 0 {
		if j := strings.Index(from[i:], ">"); j > 0 {
			return from[i+1 : i+j]
		}
	}
	return from
}

// ---------- Log (development) ----------

// Log "sends" by logging. Emails are also stored in email_messages by the job
// handler, so developers can read verification links from the admin email log.
type Log struct{ Logger *slog.Logger }

func (l *Log) Name() string { return "log" }

func (l *Log) Send(_ context.Context, m Message) error {
	l.Logger.Info("email (log mailer)", "to", m.To, "subject", m.Subject, "body", m.Body)
	return nil
}

// ---------- Templates ----------

type tmpl struct {
	subject *template.Template
	body    *template.Template
}

var templates = map[string]tmpl{}

func register(name, subject, body string) {
	templates[name] = tmpl{
		subject: template.Must(template.New(name + "_s").Parse(subject)),
		body:    template.Must(template.New(name + "_b").Parse(body)),
	}
}

func init() {
	register("verify_email", "Verify your ServiceSphere email",
		"Hi {{.name}},\n\nWelcome to ServiceSphere! Confirm your email address by opening this link:\n\n{{.link}}\n\nThe link expires in 48 hours. If you did not create an account, ignore this message.\n\n— ServiceSphere")
	register("password_reset", "Reset your ServiceSphere password",
		"Hi {{.name}},\n\nSomeone (hopefully you) asked to reset your password. Open this link to choose a new one:\n\n{{.link}}\n\nThe link expires in 1 hour and can be used once. If you did not request this, you can ignore this email; your password is unchanged.\n\n— ServiceSphere")
	register("password_changed", "Your ServiceSphere password was changed",
		"Hi {{.name}},\n\nYour password was just changed and all other sessions were signed out. If this wasn't you, reset your password immediately and contact support.\n\n— ServiceSphere")
	register("notification", "{{.title}}",
		"Hi {{.name}},\n\n{{.body}}\n\nOpen ServiceSphere: {{.link}}\n\n— ServiceSphere")
}

// Render produces a Message from a template name and data.
func Render(job EmailJob) (Message, error) {
	t, ok := templates[job.Template]
	if !ok {
		return Message{}, fmt.Errorf("unknown email template %q", job.Template)
	}
	var s, b bytes.Buffer
	if err := t.subject.Execute(&s, job.Data); err != nil {
		return Message{}, err
	}
	if err := t.body.Execute(&b, job.Data); err != nil {
		return Message{}, err
	}
	return Message{To: job.To, Subject: s.String(), Body: b.String()}, nil
}
