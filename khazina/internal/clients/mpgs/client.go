package mpgs

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

const APIVersion = 100

var ErrUnreadableAnswer = errors.New("mpgs answer is not the JSON we expect")

type Config struct {
	Host       string
	MerchantID string
	Password   string
}

type Client struct {
	host       string
	base       string
	merchantID string
	auth       string
	http       *http.Client
}

func New(cfg Config, httpClient *http.Client) (*Client, error) {
	if cfg.Host == "" || cfg.MerchantID == "" || cfg.Password == "" {
		return nil, errors.New("mpgs needs a host, a merchant id and a password")
	}
	if strings.ContainsAny(cfg.Host, "/?#@ \\") {
		return nil, fmt.Errorf("mpgs host %q must be a bare host name such as credimax.gateway.mastercard.com", cfg.Host)
	}
	return &Client{
		host:       cfg.Host,
		base:       Origin(cfg.Host),
		merchantID: cfg.MerchantID,
		auth:       "Basic " + base64.StdEncoding.EncodeToString([]byte("merchant."+cfg.MerchantID+":"+cfg.Password)),
		http:       httpClient,
	}, nil
}

func Origin(host string) string {
	return "https://" + host
}

func SessionScriptURL(host, merchantID string) string {
	return fmt.Sprintf("%s/form/version/%d/merchant/%s/session.js", Origin(host), APIVersion, url.PathEscape(merchantID))
}

func (c *Client) SessionScriptURL() string {
	return SessionScriptURL(c.host, c.merchantID)
}

func (c *Client) CreateSession(ctx context.Context) (SessionResponse, error) {
	var out SessionResponse
	err := c.do(ctx, http.MethodPost, []string{"session"}, struct{}{}, &out)
	return out, err
}

func (c *Client) RetrieveSession(ctx context.Context, sessionID string) (SessionResponse, error) {
	var out SessionResponse
	err := c.do(ctx, http.MethodGet, []string{"session", sessionID}, nil, &out)
	return out, err
}

func (c *Client) InitiateAuthentication(ctx context.Context, orderID, transactionID string, r InitiateAuthenticationRequest) (TransactionResponse, error) {
	r.APIOperation = "INITIATE_AUTHENTICATION"
	return c.transaction(ctx, http.MethodPut, orderID, transactionID, r)
}

func (c *Client) AuthenticatePayer(ctx context.Context, orderID, transactionID string, r AuthenticatePayerRequest) (TransactionResponse, error) {
	r.APIOperation = "AUTHENTICATE_PAYER"
	return c.transaction(ctx, http.MethodPut, orderID, transactionID, r)
}

func (c *Client) Pay(ctx context.Context, orderID, transactionID string, r PayRequest) (TransactionResponse, error) {
	r.APIOperation = "PAY"
	return c.transaction(ctx, http.MethodPut, orderID, transactionID, r)
}

func (c *Client) RetrieveTransaction(ctx context.Context, orderID, transactionID string) (TransactionResponse, error) {
	return c.transaction(ctx, http.MethodGet, orderID, transactionID, nil)
}

func (c *Client) PaymentOptionsInquiry(ctx context.Context) (PaymentOptionsResponse, error) {
	var out PaymentOptionsResponse
	err := c.do(ctx, http.MethodPost, []string{"paymentOptionsInquiry"}, struct{}{}, &out)
	return out, err
}

func (c *Client) transaction(ctx context.Context, method, orderID, transactionID string, body any) (TransactionResponse, error) {
	var out TransactionResponse
	err := c.do(ctx, method, []string{"order", orderID, "transaction", transactionID}, body, &out)
	return out, err
}

func (c *Client) do(ctx context.Context, method string, path []string, body, out any) error {
	segments := make([]string, len(path))
	for i, p := range path {
		if p == "" {
			return fmt.Errorf("mpgs path %v has an empty segment", path)
		}
		segments[i] = url.PathEscape(p)
	}
	target := fmt.Sprintf("%s/api/rest/version/%d/merchant/%s/%s", c.base, APIVersion, url.PathEscape(c.merchantID), strings.Join(segments, "/"))

	var reader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("encode mpgs request: %w", err)
		}
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, target, reader)
	if err != nil {
		return fmt.Errorf("build mpgs request: %w", err)
	}
	req.Header.Set("Authorization", c.auth)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("read mpgs answer: %w", err)
	}

	var envelope struct {
		Result string    `json:"result"`
		Error  *APIError `json:"error"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil {
		return fmt.Errorf("%w: HTTP %d: %w", ErrUnreadableAnswer, resp.StatusCode, err)
	}
	if envelope.Result == "ERROR" {
		apiErr := APIError{}
		if envelope.Error != nil {
			apiErr = *envelope.Error
		}
		apiErr.HTTPStatus = resp.StatusCode
		return &apiErr
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("%w: HTTP %d with result %q", ErrUnreadableAnswer, resp.StatusCode, envelope.Result)
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("%w: %w", ErrUnreadableAnswer, err)
	}
	return nil
}

type APIError struct {
	HTTPStatus     int    `json:"-"`
	Cause          string `json:"cause"`
	Explanation    string `json:"explanation"`
	Field          string `json:"field"`
	SupportCode    string `json:"supportCode"`
	ValidationType string `json:"validationType"`
}

func (e *APIError) Error() string {
	msg := fmt.Sprintf("mpgs error %s (HTTP %d): %s", e.Cause, e.HTTPStatus, e.Explanation)
	if e.Field != "" {
		msg += " (field " + e.Field + ")"
	}
	if e.SupportCode != "" {
		msg += " (support code " + e.SupportCode + ")"
	}
	return msg
}

func (e *APIError) InvalidRequest() bool {
	return e.Cause == "INVALID_REQUEST"
}
