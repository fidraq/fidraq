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
