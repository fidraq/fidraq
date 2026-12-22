package mpgs

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
)

const dataVersion = 1

type data struct {
	V         int        `json:"v"`
	Session   string     `json:"session"`
	Challenge *challenge `json:"challenge,omitempty"`
	Payer     *payer     `json:"payer,omitempty"`
}

type payer struct {
	ReturnURL string          `json:"return_url"`
	Browser   gateway.Browser `json:"browser"`
	MethodURL string          `json:"method_url"`
	Method    string          `json:"method_data"`
}

type challenge struct {
	URL  string `json:"url"`
	CReq string `json:"creq"`
}

func readData(raw json.RawMessage) (data, error) {
	if len(raw) == 0 {
		return data{}, errors.New("mpgs attempt has no gateway data")
	}
	var d data
	if err := json.Unmarshal(raw, &d); err != nil {
		return data{}, fmt.Errorf("read mpgs gateway data: %w", err)
	}
	if d.V != dataVersion {
		return data{}, fmt.Errorf("mpgs gateway data has version %d, this code reads %d", d.V, dataVersion)
	}
	if d.Session == "" {
		return data{}, errors.New("mpgs gateway data has no session")
	}
	return d, nil
}

func (d data) raw() (json.RawMessage, error) {
	b, err := json.Marshal(d)
	if err != nil {
		return nil, fmt.Errorf("encode mpgs gateway data: %w", err)
	}
	return b, nil
}
