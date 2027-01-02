package mpgstest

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
	"os"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"github.com/fidraq/fidraq/khazina/internal/clients/mpgs"
)

const (
	FrictionlessCard = "5123456789012346"
	ChallengeCard    = "5123450000000008"
	MadaMastercard   = "5297410588409146"
)

type Expiry struct {
	Month string
	Year  string
}

var (
	Approved            = Expiry{"01", "39"}
	Declined            = Expiry{"05", "39"}
	ExpiredCard         = Expiry{"04", "27"}
	TimedOut            = Expiry{"08", "28"}
	AcquirerSystemError = Expiry{"01", "37"}
	UnspecifiedFailure  = Expiry{"02", "37"}
	Unknown             = Expiry{"05", "37"}
)

type ChallengeResult string

const (
	Authenticated   ChallengeResult = "AUTHENTICATED"
	Unauthenticated ChallengeResult = "UNAUTHENTICATED"
	Cancelled       ChallengeResult = "CANCELLED_AUTHENTICATION"
	NotAvailable    ChallengeResult = "AUTHENTICATION_NOT_AVAILABLE"
	Rejected        ChallengeResult = "AUTHENTICATION_REJECTED"
	ServerError     ChallengeResult = "AUTHENTICATION_SERVER_ERROR"
	PolicyError     ChallengeResult = "API_GW_ASM_POLICY_ERROR"
)

const PublicIP = "8.8.8.8"

func Config(t *testing.T) mpgs.Config {
	t.Helper()
	base := os.Getenv("KHAZINA_TEST_MPGS_BASE_URL")
	cfg := mpgs.Config{
		Host:       strings.TrimSuffix(strings.TrimPrefix(base, "https://"), "/"),
		MerchantID: os.Getenv("KHAZINA_TEST_MPGS_MERCHANT_ID"),
		Password:   os.Getenv("KHAZINA_TEST_MPGS_API_PASSWORD"),
	}
	if cfg.Host == "" || cfg.MerchantID == "" || cfg.Password == "" {
		t.Fatal("the sandbox tests need KHAZINA_TEST_MPGS_BASE_URL, KHAZINA_TEST_MPGS_MERCHANT_ID and KHAZINA_TEST_MPGS_API_PASSWORD (mise.local.toml)")
	}
	return cfg
}

func FillCard(ctx context.Context, cfg mpgs.Config, sessionID, number string, expiry Expiry) error {
	return fillCard(ctx, cfg, sessionID, map[string]any{
		"number":       number,
		"expiry":       map[string]string{"month": expiry.Month, "year": expiry.Year},
		"securityCode": "100",
	})
}

func FillCardWithoutSecurityCode(ctx context.Context, cfg mpgs.Config, sessionID, number string, expiry Expiry) error {
	return fillCard(ctx, cfg, sessionID, map[string]any{
		"number": number,
		"expiry": map[string]string{"month": expiry.Month, "year": expiry.Year},
	})
}

func fillCard(ctx context.Context, cfg mpgs.Config, sessionID string, card map[string]any) error {
	body, err := json.Marshal(map[string]any{
		"sourceOfFunds": map[string]any{
			"type":     "CARD",
			"provided": map[string]any{"card": card},
		},
	})
	if err != nil {
		return err
	}
	target := fmt.Sprintf("https://%s/api/rest/version/%d/merchant/%s/session/%s", cfg.Host, mpgs.APIVersion, url.PathEscape(cfg.MerchantID), url.PathEscape(sessionID))
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, target, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte("merchant."+cfg.MerchantID+":"+cfg.Password)))
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	answer, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("fill the session with a card: HTTP %d: %s", resp.StatusCode, answer)
	}
	return nil
}

func Challenge(ctx context.Context, acsURL string, fields map[string]string, result ChallengeResult, returnURL string) (map[string]string, error) {
	ret, err := url.Parse(returnURL)
	if err != nil {
		return nil, err
	}
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	action, values := acsURL, fields
	for range 6 {
		target, err := url.Parse(action)
		if err != nil {
			return nil, err
		}
		if target.Host == ret.Host {
			return values, nil
		}
		form := url.Values{}
		for k, v := range values {
			form.Set(k, v)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, action, strings.NewReader(form.Encode()))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := client.Do(req)
		if err != nil {
			return nil, err
		}
		page, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			return nil, err
		}
		next, nextValues, err := firstForm(page, resp.Request.URL)
		if err != nil {
			return nil, fmt.Errorf("challenge step at %s (HTTP %d): %w", action, resp.StatusCode, err)
		}
		if _, ok := nextValues["selectAuthResult"]; ok {
			nextValues["selectAuthResult"] = string(result)
		}
		action, values = next, nextValues
	}
	return nil, errors.New("the challenge never posted back to the return URL")
}

func DeviceCheck(ctx context.Context, methodURL string, fields map[string]string) (int, error) {
	action, values := methodURL, fields
	for pages := 1; pages <= 4; pages++ {
		form := url.Values{}
		for k, v := range values {
			form.Set(k, v)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, action, strings.NewReader(form.Encode()))
		if err != nil {
			return pages, err
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return pages, err
		}
		page, err := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if err != nil {
			return pages, err
		}
		if resp.StatusCode >= 400 {
			return pages, fmt.Errorf("device check page %s answered HTTP %d", action, resp.StatusCode)
		}
		next, nextValues, err := firstForm(page, resp.Request.URL)
		if err != nil {
			return pages, nil
		}
		action, values = next, nextValues
	}
	return 4, errors.New("the device check kept posting forms")
}

func firstForm(page []byte, base *url.URL) (string, map[string]string, error) {
	doc, err := html.Parse(bytes.NewReader(page))
	if err != nil {
		return "", nil, err
	}
	var form *html.Node
	var find func(*html.Node)
	find = func(n *html.Node) {
		if form != nil {
			return
		}
		if n.Type == html.ElementNode && n.Data == "form" {
			form = n
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			find(c)
		}
	}
	find(doc)
	if form == nil {
		return "", nil, errors.New("no form on the page")
	}
	action, err := base.Parse(attr(form, "action"))
	if err != nil {
		return "", nil, err
	}
	values := map[string]string{}
	var collect func(*html.Node)
	collect = func(n *html.Node) {
		if n.Type == html.ElementNode && (n.Data == "input" || n.Data == "select") && attr(n, "name") != "" {
			values[attr(n, "name")] = attr(n, "value")
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			collect(c)
		}
	}
	collect(form)
	return action.String(), values, nil
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}
