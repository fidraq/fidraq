package config

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"reflect"
	"strings"

	"github.com/rs/zerolog/log"
	"github.com/spf13/viper"
)

type Config struct {
	DatabaseURL    string `mapstructure:"DATABASE_URL"`
	Port           int    `mapstructure:"PORT"`
	AdminAddr      string `mapstructure:"ADMIN_ADDR"`
	EncryptionKey  string `mapstructure:"ENCRYPTION_KEY"`
	Emailer        string `mapstructure:"EMAILER"`
	ResendAPIKey   string `mapstructure:"RESEND_API_KEY"`
	SMTPAddr       string `mapstructure:"SMTP_ADDR"`
	SMTPUsername   string `mapstructure:"SMTP_USERNAME"`
	SMTPPassword   string `mapstructure:"SMTP_PASSWORD"`
	DashboardURL   string `mapstructure:"DASHBOARD_URL"`
	TrustedProxies string `mapstructure:"TRUSTED_PROXIES"`
	CheckoutURL    string `mapstructure:"CHECKOUT_URL"`
	APIURL         string `mapstructure:"API_URL"`
	AlertWebhook   string `mapstructure:"ALERT_WEBHOOK_URL"`
	CheckoutLimit  int    `mapstructure:"CHECKOUT_CALLS_PER_MINUTE"`
	LinkOpenLimit  int    `mapstructure:"LINK_OPENS_PER_MINUTE"`
	SignInLimit    int    `mapstructure:"SIGN_IN_EMAILS_PER_MINUTE"`
	APIKeyLimit    int    `mapstructure:"API_KEY_CALLS_PER_MINUTE"`
	APIKeyFailures int    `mapstructure:"API_KEY_FAILURES_PER_MINUTE"`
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
	if c.DatabaseURL == "" {
		return errors.New("DATABASE_URL is required")
	}
	if _, err := hostOf("DASHBOARD_URL", c.DashboardURL); err != nil {
		return err
	}
	if _, err := hostOf("CHECKOUT_URL", c.CheckoutURL); err != nil {
		return err
	}
	if _, err := hostOf("API_URL", c.APIURL); err != nil {
		return err
	}
	if c.AlertWebhook != "" {
		if _, err := hostOf("ALERT_WEBHOOK_URL", c.AlertWebhook); err != nil {
			return err
		}
	}
	if c.CheckoutLimit < 1 {
		return errors.New("CHECKOUT_CALLS_PER_MINUTE must be at least 1")
	}
	if c.LinkOpenLimit < 1 {
		return errors.New("LINK_OPENS_PER_MINUTE must be at least 1")
	}
	if c.SignInLimit < 1 {
		return errors.New("SIGN_IN_EMAILS_PER_MINUTE must be at least 1")
	}
	if c.APIKeyLimit < 1 {
		return errors.New("API_KEY_CALLS_PER_MINUTE must be at least 1")
	}
	if c.APIKeyFailures < 1 {
		return errors.New("API_KEY_FAILURES_PER_MINUTE must be at least 1")
	}
	if c.Port == 0 {
		return errors.New("PORT is required")
	}
	if _, port, err := net.SplitHostPort(c.AdminAddr); err != nil || port == "" {
		return fmt.Errorf("ADMIN_ADDR must be an address like :9464 or 127.0.0.1:9464, not %q", c.AdminAddr)
	}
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
	if _, err := c.ParseTrustedProxies(); err != nil {
		return err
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

func (c *Config) GetEncryptionKey() ([]byte, error) {
	return base64.StdEncoding.DecodeString(c.EncryptionKey)
}
