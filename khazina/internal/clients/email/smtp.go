package email

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/netip"
	"slices"
	"strconv"
	"time"

	gomail "github.com/wneessen/go-mail"
)

const sendLimit = 15 * time.Second

type SMTPConfig struct {
	From     string
	Addr     string
	Username string
	Password string
}

type smtpEmailer struct {
	from    string
	addr    string
	host    string
	port    int
	options []gomail.Option
	dial    gomail.DialContextFunc
}

func NewSMTPEmailer(cfg SMTPConfig) (Emailer, error) {
	from, err := mail.ParseAddress(cfg.From)
	if err != nil {
		return nil, fmt.Errorf("MAIL_FROM must be a sender like Fidraq <no-reply@example.com>, on a domain your SMTP provider has verified: %w", err)
	}
	host, port, err := net.SplitHostPort(cfg.Addr)
	if err != nil {
		return nil, fmt.Errorf("SMTP_ADDR must be host:port, like localhost:1025: %w", err)
	}
	number, err := strconv.Atoi(port)
	if err != nil || number < 1 || number > 65535 {
		return nil, fmt.Errorf("SMTP_ADDR has no valid port: %q", cfg.Addr)
	}
	if number == 465 {
		return nil, fmt.Errorf("SMTP_ADDR uses port 465, which starts TLS before SMTP; use your provider's STARTTLS port instead, usually 587: %q", cfg.Addr)
	}
	if (cfg.Username == "") != (cfg.Password == "") {
		return nil, errors.New("set both SMTP_USERNAME and SMTP_PASSWORD, or neither")
	}
	options := []gomail.Option{gomail.WithPort(number), gomail.WithTLSPolicy(gomail.TLSMandatory)}
	if loopback(host) {
		options = []gomail.Option{gomail.WithPort(number), gomail.WithTLSPolicy(gomail.TLSOpportunistic)}
	}
	if cfg.Username != "" {
		options = append(options,
			gomail.WithSMTPAuth(gomail.SMTPAuthAutoDiscover),
			gomail.WithUsername(cfg.Username),
			gomail.WithPassword(cfg.Password),
		)
	}
	return &smtpEmailer{from: from.String(), addr: cfg.Addr, host: host, port: number, options: options}, nil
}

func loopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip, err := netip.ParseAddr(host)
	return err == nil && ip.IsLoopback()
}

func (e *smtpEmailer) Send(ctx context.Context, to string, email Template) error {
	msg, err := message(e.from, to, email)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, sendLimit)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("send through %s: %w", e.addr, err)
	}
	deadline, _ := ctx.Deadline()
	options := append(slices.Clone(e.options), gomail.WithTimeout(time.Until(deadline)))
	if e.dial != nil {
		options = append(options, gomail.WithDialContextFunc(e.dial))
	}
	client, err := gomail.NewClient(e.host, options...)
	if err != nil {
		return fmt.Errorf("set up the mail client for %s: %w", e.addr, err)
	}
	if err := client.DialAndSendWithContext(ctx, msg); err != nil {
		return fmt.Errorf("send through %s: %w", e.addr, err)
	}
	return nil
}

func message(from string, to string, email Template) (*gomail.Msg, error) {
	msg := gomail.NewMsg()
	if err := msg.From(from); err != nil {
		return nil, fmt.Errorf("parse the sender: %w", err)
	}
	if err := msg.To(to); err != nil {
		return nil, fmt.Errorf("parse the recipient: %w", err)
	}
	msg.Subject(email.Subject)
	msg.SetDate()
	msg.SetMessageID()
	msg.SetBodyString(gomail.TypeTextPlain, email.Text)
	msg.AddAlternativeString(gomail.TypeTextHTML, email.HTML)
	return msg, nil
}
