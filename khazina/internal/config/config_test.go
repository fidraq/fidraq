package config

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestHostsComeFromTheURLs(t *testing.T) {
	c := Config{APIURL: "https://API.fidraq.com", CheckoutURL: "http://localhost:8080/"}
	api, checkout, err := c.Hosts()
	require.NoError(t, err)
	require.Equal(t, "api.fidraq.com", api)
	require.Equal(t, "localhost:8080", checkout)
}

func TestHostsNeedFullURLs(t *testing.T) {
	for name, c := range map[string]Config{
		"no api url":      {CheckoutURL: "https://checkout.fidraq.com"},
		"no checkout url": {APIURL: "https://api.fidraq.com"},
		"no scheme":       {APIURL: "api.fidraq.com", CheckoutURL: "https://checkout.fidraq.com"},
		"another scheme":  {APIURL: "https://api.fidraq.com", CheckoutURL: "ftp://checkout.fidraq.com"},
		"no host":         {APIURL: "https://", CheckoutURL: "https://checkout.fidraq.com"},
	} {
		_, _, err := c.Hosts()
		require.Error(t, err, name)
	}
}
