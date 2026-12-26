package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestHostsComeFromTheURLs(t *testing.T) {
	c := Config{APIURL: "https://API.fidraq.com", CheckoutURL: "http://localhost:8080/", DashboardURL: "https://Dashboard.fidraq.com/home"}
	h, err := c.Hosts()
	require.NoError(t, err)
	require.Equal(t, Hosts{API: "api.fidraq.com", Checkout: "localhost:8080", Dashboard: "dashboard.fidraq.com", DashboardOrigin: "https://dashboard.fidraq.com"}, h)

	c = Config{APIURL: "https://api.fidraq.com:443", CheckoutURL: "http://checkout.fidraq.com:80", DashboardURL: "https://dashboard.fidraq.com:443/"}
	h, err = c.Hosts()
	require.NoError(t, err)
	require.Equal(t, Hosts{API: "api.fidraq.com", Checkout: "checkout.fidraq.com", Dashboard: "dashboard.fidraq.com", DashboardOrigin: "https://dashboard.fidraq.com"}, h, "browsers leave out the default port, so the hosts and the origin do too")
}

func TestHostsNeedFullURLs(t *testing.T) {
	dashboard := "https://dashboard.fidraq.com"
	for name, c := range map[string]Config{
		"no api url":       {CheckoutURL: "https://checkout.fidraq.com", DashboardURL: dashboard},
		"no checkout url":  {APIURL: "https://api.fidraq.com", DashboardURL: dashboard},
		"no dashboard url": {APIURL: "https://api.fidraq.com", CheckoutURL: "https://checkout.fidraq.com"},
		"no scheme":        {APIURL: "api.fidraq.com", CheckoutURL: "https://checkout.fidraq.com", DashboardURL: dashboard},
		"another scheme":   {APIURL: "https://api.fidraq.com", CheckoutURL: "ftp://checkout.fidraq.com", DashboardURL: dashboard},
		"no host":          {APIURL: "https://", CheckoutURL: "https://checkout.fidraq.com", DashboardURL: dashboard},
	} {
		_, err := c.Hosts()
		require.Error(t, err, name)
	}
}

func TestFidraqWillNotStartWithoutAWayToSendSignInCodes(t *testing.T) {
	c := Config{DatabaseURL: "postgres://localhost/fidraq", APIURL: "https://api.fidraq.com", CheckoutURL: "https://checkout.fidraq.com", DashboardURL: "https://dashboard.fidraq.com"}
	require.ErrorContains(t, c.Validate(), "MAIL_FROM is required")
	c.MailFrom = "Fidraq <no-reply@example.com>"
	require.ErrorContains(t, c.Validate(), "SMTP_ADDR is required")
}

func TestBrowsersAreToldToStayOnHTTPSOnlyWhenEveryAddressIsHTTPS(t *testing.T) {
	require.True(t, (&Config{DashboardURL: "https://dashboard.fidraq.com", APIURL: "https://api.fidraq.com", CheckoutURL: "https://checkout.fidraq.com"}).HTTPSOnly())
	require.False(t, (&Config{DashboardURL: "http://localhost:5173", APIURL: "http://localhost:8080", CheckoutURL: "http://localhost:8080"}).HTTPSOnly())
	require.False(t, (&Config{DashboardURL: "https://dashboard.fidraq.com", APIURL: "http://api.fidraq.com", CheckoutURL: "https://checkout.fidraq.com"}).HTTPSOnly())
}

func TestTheSignInAllowlistTakesAddressesAndWholeDomains(t *testing.T) {
	c := Config{SignInAllowed: " Salam@Fidraq.com, @Credimax.com.bh ,,"}
	got, err := c.SignInAllowlist()
	require.NoError(t, err)
	require.Equal(t, []string{"salam@fidraq.com", "@credimax.com.bh"}, got)

	for _, bad := range []string{"fidraq.com", "salam@", "a@b@c.com", "salam@localhost", "sa lam@fidraq.com"} {
		_, err := Config{SignInAllowed: bad}.SignInAllowlist()
		require.ErrorContains(t, err, "SIGN_IN_ALLOWED_EMAILS", bad)
	}
}

func TestAnInviteOnlyFidraqSaysWhereToAskForAnInvite(t *testing.T) {
	c := Config{DatabaseURL: "postgres://localhost/fidraq", MailFrom: "Fidraq <no-reply@example.com>", SMTPAddr: "smtp.example.com:587", APIURL: "https://api.fidraq.com", CheckoutURL: "https://checkout.fidraq.com", DashboardURL: "https://dashboard.fidraq.com", CheckoutLimit: 1, LinkOpenLimit: 1, SignInLimit: 1, APIKeyLimit: 1, APIKeyFailures: 1, Port: 8080, AdminAddr: ":9464", EncryptionKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=", SignInAllowed: "@fidraq.com"}
	require.ErrorContains(t, c.Validate(), "SIGN_IN_CONTACT")
	c.SignInContact = "salam@fidraq.com"
	require.NoError(t, c.Validate())
}

func TestTheLegalLinksComeInEnglishAndOptionallyArabicAsHTTPSAddresses(t *testing.T) {
	valid := func() Config {
		return Config{DatabaseURL: "postgres://localhost/fidraq", MailFrom: "Fidraq <no-reply@example.com>", SMTPAddr: "smtp.example.com:587", APIURL: "https://api.fidraq.com", CheckoutURL: "https://checkout.fidraq.com", DashboardURL: "https://dashboard.fidraq.com", CheckoutLimit: 1, LinkOpenLimit: 1, SignInLimit: 1, APIKeyLimit: 1, APIKeyFailures: 1, Port: 8080, AdminAddr: ":9464", EncryptionKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="}
	}
	c := valid()
	require.NoError(t, c.Validate(), "none is fine: the checkout shows no links")
	c.TermsURLEN, c.PrivacyURLEN = "https://shop.example/legal/terms/", "https://shop.example/legal/privacy/"
	require.NoError(t, c.Validate(), "English alone is fine: Arabic falls back to it")
	c.TermsURLAR, c.PrivacyURLAR = "https://shop.example/ar/legal/terms/", "https://shop.example/ar/legal/privacy/"
	require.NoError(t, c.Validate())
	c.PrivacyURLAR = ""
	require.NoError(t, c.Validate(), "each document falls back on its own")

	for name, want := range map[string]struct {
		set     func(*Config)
		problem string
	}{
		"arabic terms without english": {func(c *Config) {
			c.TermsURLAR, c.PrivacyURLEN = "https://shop.example/ar/terms", "https://shop.example/privacy"
		}, "LEGAL_TERMS_URL_AR is set, so set LEGAL_TERMS_URL_EN too"},
		"arabic privacy without english": {func(c *Config) {
			c.TermsURLEN, c.PrivacyURLAR = "https://shop.example/terms", "https://shop.example/ar/privacy"
		}, "LEGAL_PRIVACY_URL_AR is set, so set LEGAL_PRIVACY_URL_EN too"},
		"only terms": {func(c *Config) {
			c.TermsURLEN, c.TermsURLAR = "https://shop.example/terms", "https://shop.example/ar/terms"
		}, "set the terms and the privacy links together, or neither"},
		"only privacy": {func(c *Config) {
			c.PrivacyURLEN = "https://shop.example/privacy"
		}, "set the terms and the privacy links together, or neither"},
	} {
		c := valid()
		want.set(&c)
		require.ErrorContains(t, c.Validate(), want.problem, name)
	}
	for name, bad := range map[string]string{
		"plain http":     "http://shop.example/terms",
		"no scheme":      "shop.example/terms",
		"a path alone":   "/legal/terms",
		"no host":        "https://",
		"script":         "javascript:alert(1)",
		"a space":        "https://shop.example/our terms",
		"a quote":        `https://shop.example/",x:alert(1),y:"`,
		"a tag":          "https://shop.example/</script>",
		"a backslash":    `https://shop.example/a\b`,
		"capitals":       "HTTPS://shop.example/terms",
		"padding":        " https://shop.example/terms",
		"a nbsp":         "https://shop.example/terms\u00a0",
		"no host path":   "https:///terms",
		"quote in query": `https://shop.example/terms?x=",y`,
		"tag in query":   "https://shop.example/terms?x=<script>",
		"space in query": "https://shop.example/terms?x=a b",
		"apostrophe":     "https://shop.example/a'b",
		"backtick":       "https://shop.example/terms?x=`",
	} {
		for field, set := range map[string]func(*Config){
			"LEGAL_TERMS_URL_EN":   func(c *Config) { c.TermsURLEN = bad },
			"LEGAL_TERMS_URL_AR":   func(c *Config) { c.TermsURLAR = bad },
			"LEGAL_PRIVACY_URL_EN": func(c *Config) { c.PrivacyURLEN = bad },
			"LEGAL_PRIVACY_URL_AR": func(c *Config) { c.PrivacyURLAR = bad },
		} {
			c := valid()
			c.TermsURLEN, c.PrivacyURLEN = "https://shop.example/terms", "https://shop.example/privacy"
			set(&c)
			require.ErrorContains(t, c.Validate(), field+" must be a whole https address", name)
		}
	}
}
