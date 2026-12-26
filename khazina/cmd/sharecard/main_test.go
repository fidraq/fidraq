package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestItDrawsOneCardFromJSON(t *testing.T) {
	var out bytes.Buffer
	require.NoError(t, run(strings.NewReader(`{"lang":"en","title":"Quickstart","address":"docs.fidraq.com/quickstart/"}`), &out))
	require.Equal(t, "\x89PNG", out.String()[:4])
}

func TestItRefusesFieldsItDoesNotKnow(t *testing.T) {
	err := run(strings.NewReader(`{"lang":"en","title":"Quickstart","address":"x","page":"/quickstart/"}`), &bytes.Buffer{})
	require.ErrorContains(t, err, `unknown field "page"`)
}

func TestItRefusesMoreThanOneCard(t *testing.T) {
	err := run(strings.NewReader(`{"lang":"en","title":"A","address":"x"} {"lang":"en","title":"B","address":"x"}`), &bytes.Buffer{})
	require.ErrorContains(t, err, "more than one share card")
}
