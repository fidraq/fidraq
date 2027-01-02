package mpgs

import (
	"github.com/google/uuid"

	"context"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/fidraq/fidraq/khazina/internal/alerts"
	"github.com/fidraq/fidraq/khazina/internal/clients/mpgs"
	"github.com/fidraq/fidraq/khazina/internal/payments/gateway"
)

const (
	authTransaction    = "auth"
	captureTransaction = "capture"
	maxReference       = 40
)

var sessionKey = regexp.MustCompile(`"aes256Key"\s*:\s*"[^"]*"`)

var Redaction = gateway.Redaction{
	ResponseBody: func(b []byte) []byte {
		return sessionKey.ReplaceAll(b, []byte(`"aes256Key":"[redacted]"`))
	},
}

type Adapter struct {
	client *mpgs.Client
	notify string
}

func New(client *mpgs.Client, notificationURL string) *Adapter {
	return &Adapter{client: client, notify: notificationURL}
}

var _ gateway.Adapter = (*Adapter)(nil)

func (a *Adapter) Prepare(ctx context.Context, _ gateway.Intent, method gateway.MethodType) (gateway.ClientConfig, error) {
	if method != gateway.MethodCard {
		return gateway.ClientConfig{}, fmt.Errorf("mpgs adapter does not offer %q yet", method)
	}
	created, err := a.client.CreateSession(ctx)
	if err != nil {
		return gateway.ClientConfig{}, err
	}
	if created.Session.ID == "" {
		return gateway.ClientConfig{}, errors.New("mpgs created a session without an id")
	}
	return gateway.ClientConfig{Card: gateway.MPGSHostedSession{
		ScriptURL: a.client.SessionScriptURL(),
		SessionID: created.Session.ID,
	}}, nil
}

func (a *Adapter) Inspect(ctx context.Context, _ gateway.Intent, token string) (gateway.PaymentMethodDetails, error) {
	if token == "" {
		return gateway.PaymentMethodDetails{}, gateway.ErrInvalidToken
	}
	s, err := a.client.RetrieveSession(ctx, token)
	var apiErr *mpgs.APIError
	if errors.As(err, &apiErr) && apiErr.InvalidRequest() {
		return gateway.PaymentMethodDetails{}, fmt.Errorf("%w: %w", gateway.ErrInvalidToken, err)
	}
	if err != nil {
		return gateway.PaymentMethodDetails{}, err
	}
	if s.SourceOfFunds.Provided.Card == nil {
		return gateway.PaymentMethodDetails{}, fmt.Errorf("%w: session %s holds no card", gateway.ErrInvalidToken, token)
	}
	if s.SourceOfFunds.Provided.Card.SecurityCode == "" {
		return gateway.PaymentMethodDetails{}, fmt.Errorf("%w: session %s holds a card without a security code", gateway.ErrInvalidToken, token)
	}
	card, err := cardDetails(s.SourceOfFunds.Provided.Card)
	if err != nil {
		return gateway.PaymentMethodDetails{}, err
	}
	return gateway.PaymentMethodDetails{Card: card}, nil
}

func (a *Adapter) Start(ctx context.Context, at gateway.Attempt, in gateway.StartInput) (gateway.Step, error) {
	if in.Token == "" {
		return gateway.Step{}, gateway.ErrInvalidToken
	}
	order := OrderID(at.ID)
	d := data{V: dataVersion, Session: in.Token}
	init, err := a.client.InitiateAuthentication(ctx, order, authTransaction, mpgs.InitiateAuthenticationRequest{
		Authentication: mpgs.InitiateAuthentication{Channel: "PAYER_BROWSER", Purpose: "PAYMENT_TRANSACTION"},
		Order:          mpgs.OrderRequest{Currency: string(at.Currency), NotificationURL: a.notify},
		Session:        mpgs.SessionRef{ID: in.Token},
	})
	if err != nil {
		return gateway.Step{}, err
	}
	if authenticationStatus(init) != "AUTHENTICATION_AVAILABLE" || init.Response.GatewayRecommendation != "PROCEED" {
		return authenticationStep(ctx, at, init, d, false)
	}
	p := &payer{ReturnURL: in.ReturnURL, Browser: in.Browser}
	if m := init.Authentication.Redirect.CustomizedHTML.ThreeDS2; init.Authentication.ThreeDS2.MethodSupported == "SUPPORTED" && m.MethodURL != "" && m.MethodPostData != "" {
		p.MethodURL, p.Method = m.MethodURL, m.MethodPostData
		d.Payer = p
		return deviceCheckStep(ctx, at, init, d)
	}
	return a.authenticatePayer(ctx, at, d, p)
}

func deviceCheckStep(ctx context.Context, at gateway.Attempt, init mpgs.TransactionResponse, d data) (gateway.Step, error) {
	if err := ours(at, init, false); err != nil {
		raise(ctx, alerts.GatewayMismatch, "mpgs answer does not match the authentication we asked about", err, nil)
		return gateway.Step{}, fmt.Errorf("mpgs authentication answer is not ours: %w", err)
	}
	raw, err := d.raw()
	if err != nil {
		return gateway.Step{}, err
	}
	return gateway.Step{
		Status:               gateway.StatusRequiresAction,
		GatewayData:          raw,
		PaymentMethodDetails: shownCard(ctx, init.SourceOfFunds.Provided.Card),
		Authentication:       threeDSecure(init, nil, nil),
		NextAction: &gateway.NextAction{DeviceCheck: &gateway.DeviceCheck{
			URL:       d.Payer.MethodURL,
			Fields:    map[string]string{"threeDSMethodData": d.Payer.Method},
			WaitLimit: gateway.MaxDeviceCheckWait,
		}},
	}, nil
}

func (a *Adapter) authenticatePayer(ctx context.Context, at gateway.Attempt, d data, p *payer) (gateway.Step, error) {
	d.Payer = nil
	amount, err := at.AmountMinor.Format(at.Currency)
	if err != nil {
		return gateway.Step{}, err
	}
	order := OrderID(at.ID)
	r, err := a.client.AuthenticatePayer(ctx, order, authTransaction, mpgs.AuthenticatePayerRequest{
		Authentication: mpgs.PayerRedirect{RedirectResponseURL: p.ReturnURL},
		Device: mpgs.Device{
			Browser:   at.PayerUserAgent,
			IPAddress: ipAddress(at),
			BrowserDetails: mpgs.BrowserDetails{
				ChallengeWindowSize: "FULL_SCREEN",
				AcceptHeaders:       p.Browser.AcceptHeader,
				ColorDepth:          p.Browser.ColorDepth,
				Language:            p.Browser.Language,
				ScreenHeight:        p.Browser.ScreenHeight,
				ScreenWidth:         p.Browser.ScreenWidth,
				TimeZone:            p.Browser.TimeZoneOffset,
			},
		},
		Order:         mpgs.OrderRequest{Amount: amount, Currency: string(at.Currency)},
		Session:       mpgs.SessionRef{ID: d.Session},
		Customer:      customerOf(at.Payer),
		SourceOfFunds: nameOf(at.Payer),
	})
	var apiErr *mpgs.APIError
	if errors.As(err, &apiErr) && apiErr.InvalidRequest() {
		raw, dataErr := d.raw()
		if dataErr != nil {
			return gateway.Step{}, dataErr
		}
		return failedStep(gateway.Step{GatewayData: raw}, gateway.FailureProcessingError, apiErr.Cause), nil
	}
	if err != nil {
		return gateway.Step{}, err
	}
	return authenticationStep(ctx, at, r, d, true)
}

func (a *Adapter) Continue(ctx context.Context, at gateway.Attempt) (gateway.Step, error) {
	d, err := readData(at.GatewayData)
	if err != nil {
		return gateway.Step{}, err
	}
	if d.Payer != nil {
		return a.authenticatePayer(ctx, at, d, d.Payer)
	}
	r, err := a.client.RetrieveTransaction(ctx, OrderID(at.ID), authTransaction)
	if err != nil {
		return gateway.Step{}, err
	}
	return authenticationStep(ctx, at, r, d, true)
}

func (a *Adapter) Capture(ctx context.Context, at gateway.Attempt) (gateway.Step, error) {
	d, err := readData(at.GatewayData)
	if err != nil {
		return gateway.Step{}, err
	}
	amount, err := at.AmountMinor.Format(at.Currency)
	if err != nil {
		return gateway.Step{}, err
	}
	partial := false
	order := mpgs.OrderRequest{Amount: amount, Currency: string(at.Currency), AcceptPartialAmount: &partial, NotificationURL: a.notify}
	if len(at.Reference) <= maxReference {
		order.Reference = at.Reference
	}
	r, err := a.client.Pay(ctx, OrderID(at.ID), captureTransaction, mpgs.PayRequest{
		Authentication: mpgs.PayAuthentication{TransactionID: authTransaction},
		Device:         payDevice(at),
		Order:          order,
		Session:        mpgs.SessionRef{ID: d.Session},
	})
	var apiErr *mpgs.APIError
	if errors.As(err, &apiErr) {
		return rejectedCapture(ctx, apiErr)
	}
	if err != nil {
		return gateway.Step{}, err
	}
	return captureStep(ctx, at, r)
}

func (a *Adapter) Status(ctx context.Context, at gateway.Attempt) (gateway.Step, error) {
	order := OrderID(at.ID)
	r, err := a.client.RetrieveTransaction(ctx, order, captureTransaction)
	var apiErr *mpgs.APIError
	if errors.As(err, &apiErr) && apiErr.InvalidRequest() && strings.HasPrefix(apiErr.Explanation, "Unable to find order "+order+" and transaction "+captureTransaction+" ") {
		return gateway.Step{}, fmt.Errorf("%w: %w", gateway.ErrTransactionNotFound, err)
	}
	if errors.As(err, &apiErr) {
		raise(ctx, alerts.GatewayUnexpected, "mpgs refused to read a capture", apiErr, nil)
	}
	if err != nil {
		return gateway.Step{}, err
	}
	step, err := captureStep(ctx, at, r)
	if err == nil && step.Failure != nil && step.Failure.GatewayCode == "UNKNOWN" {
		return gateway.Step{}, gateway.ErrOutcomeUnclear
	}
	return step, err
}

func (a *Adapter) Capabilities(ctx context.Context) (gateway.Capabilities, error) {
	r, err := a.client.PaymentOptionsInquiry(ctx)
	var apiErr *mpgs.APIError
	if errors.As(err, &apiErr) && apiErr.HTTPStatus == 401 {
		return gateway.Capabilities{}, fmt.Errorf("%w: %w", gateway.ErrInvalidCredentials, err)
	}
	if err != nil {
		return gateway.Capabilities{}, err
	}
	c := gateway.Capabilities{CardBrands: []gateway.CardBrand{}, Currencies: []string{}}
	if r.PaymentTypes.Card == nil {
		return c, nil
	}
	for _, t := range r.PaymentTypes.Card.CardTypes {
		if brand := cardBrand(t.CardType); !slices.Contains(c.CardBrands, brand) {
			c.CardBrands = append(c.CardBrands, brand)
		}
	}
	for _, cur := range r.PaymentTypes.Card.Currencies {
		c.Currencies = append(c.Currencies, cur.Currency)
	}
	return c, nil
}

var notPublic = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("2001:db8::/32"),
}

func ipAddress(at gateway.Attempt) string {
	ip := at.PayerIP.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() {
		return ""
	}
	for _, prefix := range notPublic {
		if prefix.Contains(ip) {
			return ""
		}
	}
	return ip.String()
}

func payDevice(at gateway.Attempt) *mpgs.PayDevice {
	ip := ipAddress(at)
	if ip == "" {
		return nil
	}
	return &mpgs.PayDevice{IPAddress: ip}
}

func raise(ctx context.Context, kind alerts.Kind, message string, err error, fields map[string]string) {
	a := alerts.Alert{Kind: kind, Message: message, Fields: fields, Err: err}
	var apiErr *mpgs.APIError
	if errors.As(err, &apiErr) && apiErr.SupportCode != "" {
		a.Fields = map[string]string{"support_code": apiErr.SupportCode}
		for k, v := range fields {
			a.Fields[k] = v
		}
	}
	alerts.Raise(ctx, a)
}

func cardBrand(cardType string) gateway.CardBrand {
	key := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, cardType)
	switch key {
	case "amex", "americanexpress":
		return gateway.BrandAmex
	case "dinersclub", "diners":
		return gateway.BrandDinersClub
	case "chinaunionpay", "unionpay":
		return gateway.BrandUnionPay
	case "discover", "jcb", "maestro", "mastercard", "rupay", "uatp", "visa":
		return gateway.CardBrand(key)
	}
	return gateway.CardBrand(strings.ToLower(strings.TrimSpace(cardType)))
}

func OrderID(attemptID uuid.UUID) string {
	return attemptID.String()
}

func customerOf(p gateway.Payer) *mpgs.Customer {
	c := mpgs.Customer{Email: p.Email, MobilePhone: p.Phone}
	if c == (mpgs.Customer{}) {
		return nil
	}
	return &c
}

func nameOf(p gateway.Payer) *mpgs.NamedFunds {
	if p.Name == "" {
		return nil
	}
	return &mpgs.NamedFunds{Provided: mpgs.NamedProvided{Card: mpgs.NamedCard{NameOnCard: p.Name}}}
}
