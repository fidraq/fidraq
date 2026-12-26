package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"reflect"
	"regexp"
	"strings"

	"github.com/rs/zerolog/log"
	"github.com/spf13/viper"
)

type Config struct {
	DatabaseURL    string `mapstructure:"DATABASE_URL"`
	Port           int    `mapstructure:"PORT"`
	AdminAddr      string `mapstructure:"ADMIN_ADDR"`
	EncryptionKey  string `mapstructure:"ENCRYPTION_KEY"`
	MailFrom       string `mapstructure:"MAIL_FROM"`
	SMTPAddr       string `mapstructure:"SMTP_ADDR"`
	SMTPUsername   string `mapstructure:"SMTP_USERNAME"`
	SMTPPassword   string `mapstructure:"SMTP_PASSWORD"`
	DashboardURL   string `mapstructure:"DASHBOARD_URL"`
	TrustedProxies string `mapstructure:"TRUSTED_PROXIES"`
	CheckoutURL    string `mapstructure:"CHECKOUT_URL"`
	APIURL         string `mapstructure:"API_URL"`
	CheckoutLimit  int    `mapstructure:"CHECKOUT_CALLS_PER_MINUTE"`
	LinkOpenLimit  int    `mapstructure:"LINK_OPENS_PER_MINUTE"`
	SignInLimit    int    `mapstructure:"SIGN_IN_EMAILS_PER_MINUTE"`
	APIKeyLimit    int    `mapstructure:"API_KEY_CALLS_PER_MINUTE"`
	APIKeyFailures int    `mapstructure:"API_KEY_FAILURES_PER_MINUTE"`
	SignInAllowed  string `mapstructure:"SIGN_IN_ALLOWED_EMAILS"`
	SignInContact  string `mapstructure:"SIGN_IN_CONTACT"`
	TermsURLEN     string `mapstructure:"LEGAL_TERMS_URL_EN"`
	TermsURLAR     string `mapstructure:"LEGAL_TERMS_URL_AR"`
	PrivacyURLEN   string `mapstructure:"LEGAL_PRIVACY_URL_EN"`
	PrivacyURLAR   string `mapstructure:"LEGAL_PRIVACY_URL_AR"`
}

const (
	defaultCheckoutLimit = 30
	defaultLinkOpenLimit = 10
	defaultSignInLimit   = 10
	defaultAPIKeyLimit   = 1500
	defaultKeyFailures   = 20
	defaultAdminAddr     = "127.0.0.1:9464"
)

func LoadConfig() (*Config, error) {
	t := reflect.TypeOf(Config{})
	for i := 0; i < t.NumField(); i++ {
		if tag := t.Field(i).Tag.Get("mapstructure"); tag != "" {
			if err := viper.BindEnv(tag); err != nil {
				log.Warn().Err(err).Str("config_tag", tag).Msg("failed to bind env")
				continue
			}
		}
	}

	viper.AutomaticEnv()
	viper.SetDefault("CHECKOUT_CALLS_PER_MINUTE", defaultCheckoutLimit)
	viper.SetDefault("LINK_OPENS_PER_MINUTE", defaultLinkOpenLimit)
	viper.SetDefault("SIGN_IN_EMAILS_PER_MINUTE", defaultSignInLimit)
	viper.SetDefault("API_KEY_CALLS_PER_MINUTE", defaultAPIKeyLimit)
	viper.SetDefault("API_KEY_FAILURES_PER_MINUTE", defaultKeyFailures)
	viper.SetDefault("ADMIN_ADDR", defaultAdminAddr)

	var cfg Config
	if err := viper.Unmarshal(&cfg); err != nil {
		return nil, err
	}

	if err := cfg.Validate(); err != nil {
		return nil, err
	}

	return &cfg, nil
}

func (c *Config) Validate() error {
	for _, field := range []struct {
		value   string
		problem string
	}{
		{c.DatabaseURL, "DATABASE_URL is required"},
		{c.MailFrom, "MAIL_FROM is required: the sender of sign-in codes, like Fidraq <no-reply@example.com>, on a domain your SMTP provider has verified"},
		{c.SMTPAddr, "SMTP_ADDR is required: the SMTP server that sends sign-in codes, like smtp.resend.com:587"},
	} {
		if field.value == "" {
			return errors.New(field.problem)
		}
	}
	for _, u := range []struct{ name, value string }{{"DASHBOARD_URL", c.DashboardURL}, {"CHECKOUT_URL", c.CheckoutURL}, {"API_URL", c.APIURL}} {
		if _, err := hostOf(u.name, u.value); err != nil {
			return err
		}
	}
	for _, limit := range []struct {
		name  string
		value int
	}{
		{"CHECKOUT_CALLS_PER_MINUTE", c.CheckoutLimit},
		{"LINK_OPENS_PER_MINUTE", c.LinkOpenLimit},
		{"SIGN_IN_EMAILS_PER_MINUTE", c.SignInLimit},
		{"API_KEY_CALLS_PER_MINUTE", c.APIKeyLimit},
		{"API_KEY_FAILURES_PER_MINUTE", c.APIKeyFailures},
	} {
		if limit.value < 1 {
			return fmt.Errorf("%s must be at least 1", limit.name)
		}
	}
	if c.Port == 0 {
		return errors.New("PORT is required")
	}
	if err := c.validSignIn(); err != nil {
		return err
	}
	if err := c.validLegal(); err != nil {
		return err
	}
	if _, port, err := net.SplitHostPort(c.AdminAddr); err != nil || port == "" {
		return fmt.Errorf("ADMIN_ADDR must be an address like :9464 or 127.0.0.1:9464, not %q", c.AdminAddr)
	}
	if err := c.validEncryptionKey(); err != nil {
		return err
	}
	if _, err := c.ParseTrustedProxies(); err != nil {
		return err
	}
	return nil
}

func (c *Config) validEncryptionKey() error {
	if c.EncryptionKey == "" {
		return errors.New("ENCRYPTION_KEY is required")
	}
	key, err := base64.StdEncoding.DecodeString(c.EncryptionKey)
	if err != nil {
		return errors.New("ENCRYPTION_KEY must be base64 encoded")
	}
	if len(key) != 32 {
		return errors.New("ENCRYPTION_KEY must be 32 bytes (256-bit)")
	}
	return nil
}

type Hosts struct {
	API             string
	Checkout        string
	Dashboard       string
	DashboardOrigin string
}

func (c *Config) Hosts() (Hosts, error) {
	var h Hosts
	var err error
	if h.API, err = hostOf("API_URL", c.APIURL); err != nil {
		return Hosts{}, err
	}
	if h.Checkout, err = hostOf("CHECKOUT_URL", c.CheckoutURL); err != nil {
		return Hosts{}, err
	}
	if h.Dashboard, err = hostOf("DASHBOARD_URL", c.DashboardURL); err != nil {
		return Hosts{}, err
	}
	u, _ := url.Parse(c.DashboardURL)
	h.DashboardOrigin = strings.ToLower(u.Scheme) + "://" + h.Dashboard
	return h, nil
}

func hostOf(name, raw string) (string, error) {
	if raw == "" {
		return "", fmt.Errorf("%s is required", name)
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("%s must be an http or https URL with a host, like https://api.example.com", name)
	}
	host := strings.ToLower(u.Host)
	defaultPort := map[string]string{"http": ":80", "https": ":443"}[strings.ToLower(u.Scheme)]
	return strings.TrimSuffix(host, defaultPort), nil
}

func (c *Config) ParseTrustedProxies() ([]netip.Prefix, error) {
	var prefixes []netip.Prefix
	for _, entry := range strings.Split(c.TrustedProxies, ",") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if !strings.Contains(entry, "/") {
			addr, err := netip.ParseAddr(entry)
			if err != nil {
				return nil, fmt.Errorf("TRUSTED_PROXIES: %q is not an IP or CIDR", entry)
			}
			prefixes = append(prefixes, netip.PrefixFrom(addr, addr.BitLen()))
			continue
		}
		prefix, err := netip.ParsePrefix(entry)
		if err != nil {
			return nil, fmt.Errorf("TRUSTED_PROXIES: %q is not an IP or CIDR", entry)
		}
		prefixes = append(prefixes, prefix.Masked())
	}
	return prefixes, nil
}

func (c *Config) HTTPSOnly() bool {
	for _, raw := range []string{c.DashboardURL, c.APIURL, c.CheckoutURL} {
		u, err := url.Parse(raw)
		if err != nil || u.Scheme != "https" {
			return false
		}
	}
	return true
}

func (c *Config) GetEncryptionKey() ([]byte, error) {
	return base64.StdEncoding.DecodeString(c.EncryptionKey)
}

func (c Config) SignInAllowlist() ([]string, error) {
	var entries []string
	for _, raw := range strings.Split(c.SignInAllowed, ",") {
		entry := strings.ToLower(strings.TrimSpace(raw))
		if entry == "" {
			continue
		}
		local, domain, ok := strings.Cut(entry, "@")
		if !ok || domain == "" || strings.Contains(domain, "@") || strings.ContainsAny(entry, " \t") || !strings.Contains(domain, ".") {
			return nil, fmt.Errorf("SIGN_IN_ALLOWED_EMAILS holds %q: give addresses like salam@fidraq.com or whole domains like @fidraq.com, separated by commas", raw)
		}
		if local == "" {
			entry = "@" + domain
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

func (c Config) validSignIn() error {
	allowed, err := c.SignInAllowlist()
	if err != nil || len(allowed) == 0 {
		return err
	}
	contact := strings.TrimSpace(c.SignInContact)
	if local, domain, ok := strings.Cut(contact, "@"); !ok || local == "" || !strings.Contains(domain, ".") || strings.ContainsAny(contact, " \t,") {
		return errors.New("SIGN_IN_ALLOWED_EMAILS is set, so set SIGN_IN_CONTACT too: the address people write to for an invite, like salam@fidraq.com")
	}
	return nil
}

var plainHTTPS = regexp.MustCompile("^https://[^\\s\"'<>\\\\`/][^\\s\"'<>\\\\`]*$")

func (c Config) validLegal() error {
	for _, doc := range []struct{ name, en, ar string }{{"LEGAL_TERMS_URL", c.TermsURLEN, c.TermsURLAR}, {"LEGAL_PRIVACY_URL", c.PrivacyURLEN, c.PrivacyURLAR}} {
		if doc.ar != "" && doc.en == "" {
			return fmt.Errorf("%s_AR is set, so set %s_EN too: English is the link every other language falls back to", doc.name, doc.name)
		}
	}
	if (c.TermsURLEN == "") != (c.PrivacyURLEN == "") {
		return errors.New("set the terms and the privacy links together, or neither: LEGAL_TERMS_URL_EN and LEGAL_PRIVACY_URL_EN")
	}
	for _, u := range []struct{ name, value string }{
		{"LEGAL_TERMS_URL_EN", c.TermsURLEN},
		{"LEGAL_TERMS_URL_AR", c.TermsURLAR},
		{"LEGAL_PRIVACY_URL_EN", c.PrivacyURLEN},
		{"LEGAL_PRIVACY_URL_AR", c.PrivacyURLAR},
	} {
		if u.value == "" {
			continue
		}
		parsed, err := url.Parse(u.value)
		if err != nil || parsed.Scheme != "https" || parsed.Host == "" || parsed.String() != u.value || !plainHTTPS.MatchString(u.value) {
			return fmt.Errorf("%s must be a whole https address with nothing that needs escaping, like https://example.com/legal/terms/, not %q", u.name, u.value)
		}
	}
	return nil
}
