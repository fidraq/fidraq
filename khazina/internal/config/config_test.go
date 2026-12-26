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

func TestTheLegalLinksComeAsAPairOfHTTPSAddresses(t *testing.T) {
	valid := func() Config {
		return Config{DatabaseURL: "postgres://localhost/fidraq", MailFrom: "Fidraq <no-reply@example.com>", SMTPAddr: "smtp.example.com:587", APIURL: "https://api.fidraq.com", CheckoutURL: "https://checkout.fidraq.com", DashboardURL: "https://dashboard.fidraq.com", CheckoutLimit: 1, LinkOpenLimit: 1, SignInLimit: 1, APIKeyLimit: 1, APIKeyFailures: 1, Port: 8080, AdminAddr: ":9464", EncryptionKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="}
	}
	c := valid()
	require.NoError(t, c.Validate(), "neither is fine: the checkout shows no links")
	c.TermsURL, c.PrivacyURL = "https://shop.example/legal/terms/", "https://shop.example/legal/privacy/"
	require.NoError(t, c.Validate())

	for name, pair := range map[string][2]string{
		"only terms":   {"https://shop.example/terms", ""},
		"only privacy": {"", "https://shop.example/privacy"},
	} {
		c := valid()
		c.TermsURL, c.PrivacyURL = pair[0], pair[1]
		require.ErrorContains(t, c.Validate(), "set both LEGAL_TERMS_URL and LEGAL_PRIVACY_URL, or neither", name)
	}
	for name, bad := range map[string]string{
		"plain http":   "http://shop.example/terms",
		"no scheme":    "shop.example/terms",
		"a path alone": "/legal/terms",
		"no host":      "https://",
		"script":       "javascript:alert(1)",
		"a space":      "https://shop.example/our terms",
		"a quote":      `https://shop.example/",x:alert(1),y:"`,
		"a tag":        "https://shop.example/</script>",
		"a backslash":  `https://shop.example/a\\b`,
		"capitals":     "HTTPS://shop.example/terms",
		"padding":      " https://shop.example/terms",
		"a nbsp":       "https://shop.example/terms\u00a0",
		"no host path": "https:///terms",
	} {
		c := valid()
		c.TermsURL, c.PrivacyURL = bad, "https://shop.example/privacy"
		require.ErrorContains(t, c.Validate(), "LEGAL_TERMS_URL must be a whole https address", name)
	}
}
