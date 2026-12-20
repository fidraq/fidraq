package webhooks

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/fidraq/fidraq/khazina/internal/pkg/publichttp"
	"github.com/fidraq/fidraq/khazina/internal/pkg/webhooksign"
)

const (
	SendTimeout  = 15 * time.Second
	userAgent    = "Fidraq-Webhooks/1"
	maxBodyShown = 1024
)

var retryAfter = []time.Duration{
	time.Minute,
	5 * time.Minute,
	30 * time.Minute,
	2 * time.Hour,
	6 * time.Hour,
	18 * time.Hour,
	46 * time.Hour,
}

func MaxAttempts() int { return len(retryAfter) + 1 }

func NextAttempt(attempt int, failedAt time.Time) (time.Time, bool) {
	if attempt < 1 || attempt > len(retryAfter) {
		return time.Time{}, false
	}
	return failedAt.Add(retryAfter[attempt-1]), true
}

type Message struct {
	ID   string
	Body []byte
}

type Target struct {
	URL    string
	Secret string
}

type Result struct {
	StatusCode int
	Body       string
	Err        error
}

func (r Result) Succeeded() bool {
	return r.Err == nil && r.StatusCode >= 200 && r.StatusCode < 300
}

var ErrNotHTTPS = errors.New("webhook addresses must use https")

type Sender struct {
	client *http.Client
}

func NewSender() *Sender {
	return &Sender{client: publichttp.Client(SendTimeout)}
}

func (s *Sender) Send(ctx context.Context, t Target, m Message, at time.Time) Result {
	req, err := s.request(ctx, t, m, at)
	if err != nil {
		return Result{Err: err}
	}
	res, err := s.client.Do(req)
	if err != nil {
		return Result{Err: err}
	}
	shown, _ := io.ReadAll(io.LimitReader(res.Body, maxBodyShown))
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<20))
	_ = res.Body.Close()
	return Result{StatusCode: res.StatusCode, Body: printable(shown)}
}

func printable(raw []byte) string {
	text := strings.ToValidUTF8(string(raw), "")
	text = strings.ReplaceAll(text, "\x00", "")
	for len(text) > maxBodyShown {
		_, size := utf8.DecodeLastRuneInString(text)
		text = text[:len(text)-size]
	}
	return text
}

func ErrorCode(err error) string {
	var dns *net.DNSError
	var netErr net.Error
	var verifyErr *tls.CertificateVerificationError
	var recordErr tls.RecordHeaderError
	var alertErr tls.AlertError
	var authorityErr x509.UnknownAuthorityError
	var hostErr x509.HostnameError
	var invalidErr x509.CertificateInvalidError
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrNotHTTPS):
		return "not_https"
	case errors.Is(err, publichttp.ErrNotPublic):
		return "not_public"
	case errors.As(err, &dns):
		return "dns"
	case errors.As(err, &verifyErr), errors.As(err, &recordErr), errors.As(err, &alertErr), errors.As(err, &authorityErr), errors.As(err, &hostErr), errors.As(err, &invalidErr):
		return "tls"
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &netErr) && netErr.Timeout():
		return "timeout"
	case errors.Is(err, syscall.ECONNREFUSED):
		return "refused"
	default:
		return "connection"
	}
}

func (s *Sender) request(ctx context.Context, t Target, m Message, at time.Time) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.URL, bytes.NewReader(m.Body))
	if err != nil {
		return nil, fmt.Errorf("build the request: %w", err)
	}
	if req.URL.Scheme != "https" {
		return nil, ErrNotHTTPS
	}
	signed, err := webhooksign.Sign(t.Secret, m.ID, at, m.Body)
	if err != nil {
		return nil, fmt.Errorf("sign: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("webhook-id", signed.ID)
	req.Header.Set("webhook-timestamp", signed.Timestamp)
	req.Header.Set("webhook-signature", signed.Signature)
	return req, nil
}
