package email

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/textproto"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAnEmailCarriesBothBodiesAndAnArabicSubject(t *testing.T) {
	built, err := message("Fidraq <no-reply@example.com>", "abualbaqa.alrundi@shop.example", Template{Subject: "رابط الدخول إلى فدراق", Text: "ادخل: https://dashboard.example/auth?token=abc", HTML: "<p dir=\"rtl\">ادخل</p>"})
	require.NoError(t, err)
	var raw bytes.Buffer
	_, err = built.WriteTo(&raw)
	require.NoError(t, err)

	msg, err := mail.ReadMessage(&raw)
	require.NoError(t, err)
	subject, err := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	require.NoError(t, err)
	require.Equal(t, "رابط الدخول إلى فدراق", subject)
	require.Equal(t, "<abualbaqa.alrundi@shop.example>", msg.Header.Get("To"))
	_, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	require.NoError(t, err)
	parts := multipart.NewReader(msg.Body, params["boundary"])
	bodies := map[string]string{}
	for {
		part, err := parts.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		require.NoError(t, err)
		body, err := io.ReadAll(decoded(part))
		require.NoError(t, err)
		bodies[strings.Split(part.Header.Get("Content-Type"), ";")[0]] = string(body)
	}
	require.Equal(t, "ادخل: https://dashboard.example/auth?token=abc", bodies["text/plain"])
	require.Equal(t, "<p dir=\"rtl\">ادخل</p>", bodies["text/html"])
}

func decoded(part *multipart.Part) io.Reader {
	switch part.Header.Get("Content-Transfer-Encoding") {
	case "quoted-printable":
		return quotedprintable.NewReader(part)
	case "base64":
		return base64.NewDecoder(base64.StdEncoding, part)
	}
	return part
}

func TestARecipientThatIsNotAnAddressIsRefused(t *testing.T) {
	_, err := message("Fidraq <no-reply@example.com>", "not an address", Template{Subject: "s", Text: "t", HTML: "h"})
	require.Error(t, err)
}

func TestTheSMTPAddressNeedsAPort(t *testing.T) {
	for _, addr := range []string{"localhost", "localhost:mail", "localhost:0", "localhost:70000"} {
		_, err := NewSMTPEmailer(SMTPConfig{From: "Fidraq <no-reply@example.com>", Addr: addr})
		require.Error(t, err, addr)
	}
	_, err := NewSMTPEmailer(SMTPConfig{From: "Fidraq <no-reply@example.com>", Addr: "localhost:1025"})
	require.NoError(t, err)
}

func TestSMTPCredentialsComeInPairs(t *testing.T) {
	_, err := NewSMTPEmailer(SMTPConfig{From: "Fidraq <no-reply@example.com>", Addr: "smtp.example:587", Username: "fidraq"})
	require.Error(t, err)
	_, err = NewSMTPEmailer(SMTPConfig{From: "Fidraq <no-reply@example.com>", Addr: "smtp.example:587", Password: "secret"})
	require.Error(t, err)
	_, err = NewSMTPEmailer(SMTPConfig{From: "Fidraq <no-reply@example.com>", Addr: "smtp.example:587", Username: "fidraq", Password: "secret"})
	require.NoError(t, err)
}

func TestAMailServerOffTheMachineMustOfferTLS(t *testing.T) {
	server := fakeSMTP(t)
	mailer, err := NewSMTPEmailer(SMTPConfig{From: "Fidraq <no-reply@example.com>", Addr: "mail.example:25"})
	require.NoError(t, err)
	mailer.(*smtpEmailer).dial = server.dial

	err = mailer.Send(context.Background(), "abualbaqa.alrundi@shop.example", Template{Subject: "Sign in", Text: "token", HTML: "<p>token</p>"})

	require.Error(t, err)
	require.Empty(t, server.data(), "nothing is sent in the clear")
}

func TestALocalMailServerReceivesTheMessage(t *testing.T) {
	server := fakeSMTP(t)
	mailer, err := NewSMTPEmailer(SMTPConfig{From: "Fidraq <no-reply@example.com>", Addr: "localhost:25"})
	require.NoError(t, err)
	mailer.(*smtpEmailer).dial = server.dial

	err = mailer.Send(context.Background(), "abualbaqa.alrundi@shop.example", Template{Subject: "رابط الدخول", Text: "ادخل", HTML: "<p>ادخل</p>"})

	require.NoError(t, err)
	require.Equal(t, "<abualbaqa.alrundi@shop.example>", server.rcpt())
	msg, err := mail.ReadMessage(strings.NewReader(server.data()))
	require.NoError(t, err)
	subject, err := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	require.NoError(t, err)
	require.Equal(t, "رابط الدخول", subject)
}

func TestAStalledMailServerNeverHoldsASignInForever(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			t.Cleanup(func() { _ = conn.Close() })
		}
	}()
	mailer, err := NewSMTPEmailer(SMTPConfig{From: "Fidraq <no-reply@example.com>", Addr: listener.Addr().String()})
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()

	started := time.Now()
	err = mailer.Send(ctx, "abualbaqa.alrundi@shop.example", Template{Subject: "Sign in", Text: "hi", HTML: "<p>hi</p>"})

	require.Error(t, err)
	require.Less(t, time.Since(started), 2*time.Second)
}

type smtpServer struct {
	addr string
	mu   sync.Mutex
	to   string
	body string
}

func (s *smtpServer) dial(ctx context.Context, network, _ string) (net.Conn, error) {
	return new(net.Dialer).DialContext(ctx, network, s.addr)
}

func (s *smtpServer) rcpt() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.to
}

func (s *smtpServer) data() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.body
}

func fakeSMTP(t *testing.T) *smtpServer {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { _ = listener.Close() })
	server := &smtpServer{addr: listener.Addr().String()}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go server.serve(conn)
		}
	}()
	return server
}

func (s *smtpServer) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	text := textproto.NewConn(conn)
	_ = text.PrintfLine("220 fake ready")
	for {
		line, err := text.ReadLine()
		if err != nil {
			return
		}
		verb := strings.ToUpper(strings.SplitN(line, " ", 2)[0])
		switch verb {
		case "EHLO", "HELO":
			_ = text.PrintfLine("250-fake")
			_ = text.PrintfLine("250 8BITMIME")
		case "RCPT":
			s.mu.Lock()
			s.to = strings.TrimPrefix(line[strings.Index(line, ":")+1:], " ")
			s.mu.Unlock()
			_ = text.PrintfLine("250 ok")
		case "DATA":
			_ = text.PrintfLine("354 go on")
			body, err := text.ReadDotBytes()
			if err != nil {
				return
			}
			s.mu.Lock()
			s.body = string(body)
			s.mu.Unlock()
			_ = text.PrintfLine("250 queued")
		case "QUIT":
			_ = text.PrintfLine("221 bye")
			return
		default:
			_ = text.PrintfLine("250 ok")
		}
	}
}

func TestTheSenderAndPortAreCheckedBeforeAnyMailIsSent(t *testing.T) {
	_, err := NewSMTPEmailer(SMTPConfig{From: "", Addr: "smtp.example:587"})
	require.ErrorContains(t, err, "MAIL_FROM must be a sender")
	_, err = NewSMTPEmailer(SMTPConfig{From: "no-reply", Addr: "smtp.example:587"})
	require.ErrorContains(t, err, "MAIL_FROM must be a sender")
	_, err = NewSMTPEmailer(SMTPConfig{From: "Fidraq <no-reply@example.com>", Addr: "smtp.example:465"})
	require.ErrorContains(t, err, "usually 587")
}
