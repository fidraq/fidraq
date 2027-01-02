package checkout

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/a-h/templ"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
	"golang.org/x/text/language"

	"github.com/fidraq/fidraq/khazina/internal/i18n"
	"github.com/fidraq/fidraq/khazina/internal/payments"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/money"
	"github.com/fidraq/fidraq/khazina/internal/pkg/phone"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/pkg/reason"
	"github.com/fidraq/fidraq/khazina/internal/transport/apierr"
	"github.com/fidraq/fidraq/khazina/internal/transport/checkout/pages"
	"github.com/fidraq/fidraq/khazina/internal/transport/middleware"
	"github.com/fidraq/fidraq/khazina/internal/transport/ratelimit"
	"github.com/fidraq/fidraq/khazina/internal/transport/rpc"
)

const (
	maxAcceptHeader  = 1024
	plainAcceptValue = "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8"
)

type PagesConfig struct {
	Sessions           payments.CheckoutSessionService
	Intents            payments.PaymentIntentService
	Links              payments.PaymentLinkService
	Limits             Limits
	LinkOpensPerMinute int
	CheckoutURL        string
	DashboardURL       string
	Legal              pages.Legal
	Now                func() time.Time
	Lookup             pages.Lookup
}

type Pages struct {
	sessions    payments.CheckoutSessionService
	intents     payments.PaymentIntentService
	links       payments.PaymentLinkService
	limits      Limits
	linkOpens   *ratelimit.Limiter
	crossOrigin *http.CrossOriginProtection
	catalog     pages.Catalog
	assets      *pages.AssetServer
	dashboard   string
	origin      string
	images      *images
	legal       pages.Legal
}

func NewPages(cfg PagesConfig) (*Pages, error) {
	lookup := cfg.Lookup
	if lookup == nil {
		lookup = reportMissingText
	}
	catalog, err := pages.LoadCatalog(lookup)
	if err != nil {
		return nil, err
	}
	assets, err := pages.LoadAssets()
	if err != nil {
		return nil, err
	}
	base, err := url.Parse(cfg.CheckoutURL)
	if err != nil || base.Scheme == "" || base.Host == "" {
		return nil, fmt.Errorf("the checkout URL %q must be an absolute URL", cfg.CheckoutURL)
	}
	dashboard, err := url.Parse(cfg.DashboardURL)
	if err != nil || dashboard.Scheme == "" || dashboard.Host == "" {
		return nil, fmt.Errorf("the dashboard URL %q must be an absolute URL", cfg.DashboardURL)
	}
	drawn, err := newImages(cfg.Now)
	if err != nil {
		return nil, err
	}
	crossOrigin := http.NewCrossOriginProtection()
	if err := crossOrigin.AddTrustedOrigin(base.Scheme + "://" + base.Host); err != nil {
		return nil, fmt.Errorf("the checkout URL %q: %w", cfg.CheckoutURL, err)
	}
	return &Pages{
		sessions:    cfg.Sessions,
		intents:     cfg.Intents,
		links:       cfg.Links,
		limits:      cfg.Limits,
		linkOpens:   ratelimit.New(cfg.LinkOpensPerMinute, trackedKeys, cfg.Now),
		crossOrigin: crossOrigin,
		catalog:     catalog,
		assets:      assets,
		dashboard:   dashboard.Scheme + "://" + dashboard.Host,
		origin:      strings.TrimSuffix(base.String(), "/"),
		images:      drawn,
		legal:       cfg.Legal,
	}, nil
}

func (p *Pages) Mount(r chi.Router) {
	r.Get("/c/{session}", p.hosted)
	r.Get("/e/{session}", p.embedded)
	r.Get("/c/{session}/element", p.element)
	r.Get("/c/{session}/image.png", p.sessionImage)
	r.Head("/c/{session}/image.png", p.sessionImage)
	r.Get("/c/{session}/challenge", p.challenge)
	r.Get("/c/{session}/attempts/{attempt}/return", p.returned)
	r.Post("/c/{session}/attempts/{attempt}/return", p.returned)
	r.Get("/l/preview", p.linkPreview)
	r.Get("/l/{link}", p.link)
	r.Get("/l/{link}/image.png", p.linkImage)
	r.Head("/l/{link}/image.png", p.linkImage)
	r.With(middleware.DataOnly).Post("/l/{link}", p.openLink)
}

func (p *Pages) MountAssets(r chi.Router) {
	r.Method(http.MethodGet, "/v1/fidraq.js", p.assets.SDK())
	r.Method(http.MethodHead, "/v1/fidraq.js", p.assets.SDK())
	r.Method(http.MethodGet, "/v1/fidraq.d.ts", p.assets.SDKTypes())
	r.Method(http.MethodGet, pages.AssetPrefix+"*", p.assets)
	r.Method(http.MethodHead, pages.AssetPrefix+"*", p.assets)
}

type pageData struct {
	SessionID    string            `json:"sessionId,omitempty"`
	Link         string            `json:"link,omitempty"`
	ClientSecret string            `json:"clientSecret,omitempty"`
	Key          string            `json:"key,omitempty"`
	Embedded     bool              `json:"embedded"`
	Element      string            `json:"element,omitempty"`
	ReturnURL    string            `json:"returnUrl,omitempty"`
	Lang         string            `json:"lang"`
	Screen       pages.Screen      `json:"screen"`
	Text         map[string]string `json:"text"`
}

type elementData struct {
	SessionID    string            `json:"sessionId"`
	IntentID     string            `json:"intentId"`
	Lang         string            `json:"lang"`
	AcceptHeader string            `json:"acceptHeader"`
	Scripts      []string          `json:"scripts"`
	Fields       []string          `json:"fields"`
	PhoneScript  string            `json:"phoneScript,omitempty"`
	Text         map[string]string `json:"text"`
}

const (
	refusedNotFound = "not_found"
	refusedTooMany  = "too_many_requests"
	refusedError    = "error"
)

func (p *Pages) view(w http.ResponseWriter, r *http.Request, framed bool) (context.Context, pages.Copy, *payments.CheckoutView, bool) {
	ctx, c := p.language(r)
	sessionID, err := publicid.Decode(publicid.Session, chi.URLParam(r, "session"))
	if err != nil {
		p.refuse(w, ctx, c, framed, refusedNotFound, nil)
		return ctx, c, nil, false
	}
	allowed, err := p.allowCheckout(r, sessionID)
	if err != nil {
		p.refuse(w, ctx, c, framed, refusedError, err)
		return ctx, c, nil, false
	}
	if !allowed {
		p.refuse(w, ctx, c, framed, refusedTooMany, nil)
		return ctx, c, nil, false
	}
	ctx = payments.WithCaller(ctx, payments.Customer{SessionID: sessionID, Key: payments.OwnPage{}})
	view, err := p.sessions.View(ctx, payments.ViewCheckoutSessionRequest{ID: sessionID})
	if err != nil {
		p.refuse(w, ctx, c, framed, refusedError, err)
		return ctx, c, nil, false
	}
	return ctx, c, view, true
}

func (p *Pages) refuse(w http.ResponseWriter, ctx context.Context, c pages.Copy, framed bool, reason string, err error) {
	if !framed {
		switch reason {
		case refusedNotFound:
			p.notFound(w, ctx, c)
		case refusedTooMany:
			p.tooMany(w, ctx, c)
		default:
			p.failed(w, ctx, c, err)
		}
		return
	}
	status, title, body := http.StatusNotFound, c.T("not_found_title"), c.T("not_found_framed_body")
	switch reason {
	case refusedTooMany:
		status, title, body = http.StatusTooManyRequests, c.T("too_many_requests"), ""
	case refusedError:
		code, message := apierr.Explain(ctx, err)
		if code == connect.CodeNotFound {
			reason = refusedNotFound
		} else {
			status, title, body = statusOf(code), c.T("error_generic"), message
		}
	}
	p.render(w, ctx, status, nil, "*", pages.MessagePage(pages.Message{Copy: c, Legal: p.legal, Assets: p.assets.Paths, Title: title, Body: body, Refused: reason}))
}

func (p *Pages) hosted(w http.ResponseWriter, r *http.Request) {
	ctx, c, view, ok := p.view(w, r, false)
	if !ok {
		return
	}
	if view.UIMode != store.CheckoutUiModeHostedPage {
		p.notFound(w, ctx, c)
		return
	}
	p.page(w, r, ctx, c, view, false)
}

func (p *Pages) embedded(w http.ResponseWriter, r *http.Request) {
	ctx, c, view, ok := p.view(w, r, true)
	if !ok {
		return
	}
	if view.UIMode != store.CheckoutUiModeEmbeddedPage {
		p.refuse(w, ctx, c, true, refusedNotFound, nil)
		return
	}
	p.page(w, r, ctx, c, view, true)
}

func (p *Pages) page(w http.ResponseWriter, r *http.Request, ctx context.Context, c pages.Copy, view *payments.CheckoutView, embedded bool) {
	amount, err := view.Amount.Display(view.Currency, c.Lang)
	if err != nil {
		p.failed(w, ctx, c, err)
		return
	}
	share := ""
	if !embedded {
		card, err := sessionCard(c, view)
		if err != nil {
			p.failed(w, ctx, c, err)
			return
		}
		share = p.imageURL(c, "/c/"+publicid.Encode(publicid.Session, view.SessionID), card)
	}
	screen := screenOf(view)
	returnURL, back := view.ReturnURL, ""
	if !embedded && view.ReturnURL != "" {
		returnURL = returnTarget(view.ReturnURL, view.SessionID)
		back = returnURL
	}
	data := pageData{
		SessionID: publicid.Encode(publicid.Session, view.SessionID),
		Embedded:  embedded,
		ReturnURL: returnURL,
		Lang:      c.Lang.String(),
		Screen:    screen,
		Text:      c.Texts(pages.HostedTexts),
	}
	element := ""
	if embedded {
		data.Element = elementSource(screen, data.SessionID, c.Lang.String(), false)
	} else {
		element = elementSource(screen, data.SessionID, c.Lang.String(), true)
		data.ClientSecret = view.ClientSecret
		if data.Key, err = encodeKey(view.Key); err != nil {
			p.failed(w, ctx, c, err)
			return
		}
	}
	p.render(w, ctx, http.StatusOK, nil, pageAncestors(view), pages.CheckoutPage(pages.Checkout{
		Copy:   c,
		Assets: p.assets.Paths,
		Summary: pages.Summary{
			Legal:         p.legal,
			Merchant:      view.MerchantName,
			Description:   view.Description,
			Amount:        amount,
			TestMode:      view.TestMode,
			OtherLanguage: withLanguage(r.URL, c.Other()),
			BackURL:       back,
			ShareImage:    share,
		},
		Screen:   screen,
		Customer: customerFields(view.Customer, view.Entered, view.Form, view.Currency),
		Embedded: embedded,
		Element:  element,
		Data:     data,
	}))
}

func elementSource(screen pages.Screen, sessionID, lang string, device bool) string {
	if screen != pages.ScreenPay {
		return ""
	}
	source := "/c/" + sessionID + "/element?lang=" + url.QueryEscape(lang)
	if device {
		source += "&theme=device"
	}
	return source
}

func (p *Pages) element(w http.ResponseWriter, r *http.Request) {
	ctx, c, view, ok := p.view(w, r, true)
	if !ok {
		return
	}
	customer := customerFields(view.Customer, view.Entered, view.Form, view.Currency)
	data := elementData{
		SessionID:    publicid.Encode(publicid.Session, view.SessionID),
		IntentID:     publicid.Encode(publicid.Intent, view.IntentID),
		Lang:         c.Lang.String(),
		AcceptHeader: acceptHeader(r),
		Scripts:      append([]string{}, view.ClientScripts...),
		Fields:       append([]string{}, customer.Asked()...),
		Text:         c.Texts(pages.ElementTexts),
	}
	if customer.Phone.Shown() {
		data.PhoneScript = p.assets.Paths.Phone
	}
	p.render(w, ctx, http.StatusOK, view.ClientOrigins, frameAncestors(view), pages.ElementPage(pages.Element{
		Device:   r.URL.Query().Get("theme") == "device",
		Copy:     c,
		Assets:   p.assets.Paths,
		Brands:   pages.Brands(view.CardBrands),
		Preload:  view.ClientScripts,
		Customer: customer,
		Data:     data,
	}))
}

func (p *Pages) challenge(w http.ResponseWriter, r *http.Request) {
	ctx, c, view, ok := p.view(w, r, true)
	if !ok {
		return
	}
	p.render(w, ctx, http.StatusOK, nil, frameAncestors(view), pages.ChallengePage(pages.Challenge{Copy: c, Assets: p.assets.Paths}))
}

func screenOf(view *payments.CheckoutView) pages.Screen {
	switch view.Status {
	case store.CheckoutSessionStatusComplete:
		return pages.ScreenPaid
	case store.CheckoutSessionStatusExpired:
		return pages.ScreenSessionExpired
	case store.CheckoutSessionStatusCanceled:
		return pages.ScreenSessionCanceled
	}
	if len(view.Methods) == 0 {
		return pages.ScreenUnavailable
	}
	return pages.ScreenPay
}

func linkScreen(page *payments.LinkPage) pages.Screen {
	if !page.Available {
		return pages.ScreenLinkUnavailable
	}
	if len(page.Methods) == 0 {
		return pages.ScreenUnavailable
	}
	return pages.ScreenPay
}

func pageAncestors(view *payments.CheckoutView) string {
	if view.UIMode == store.CheckoutUiModeEmbeddedPage {
		return sources(view.FrameHosts)
	}
	return "'none'"
}

func frameAncestors(view *payments.CheckoutView) string {
	switch view.UIMode {
	case store.CheckoutUiModeEmbeddedPage:
		return strings.TrimSpace("'self' " + strings.TrimPrefix(sources(view.FrameHosts), "'none'"))
	case store.CheckoutUiModeElements:
		return sources(view.FrameHosts)
	default:
		return "'self'"
	}
}

func sources(hosts []string) string {
	var out []string
	for _, h := range hosts {
		if h == "localhost" {
			out = append(out, "http://localhost:*", "https://localhost:*")
			continue
		}
		out = append(out, "https://"+h)
	}
	if len(out) == 0 {
		return "'none'"
	}
	return strings.Join(out, " ")
}

func customerFields(locked, entered payments.CustomerDetails, form payments.CustomerForm, currency money.Currency) pages.Customer {
	field := func(lockedValue, enteredValue string, ask payments.Ask) pages.Field {
		if lockedValue != "" {
			return pages.Field{Value: lockedValue, Locked: true}
		}
		return pages.Field{Value: enteredValue, Ask: string(ask)}
	}
	c := pages.Customer{
		Name:  field(locked.Name, entered.Name, form.Name),
		Phone: field(locked.Phone, entered.Phone, form.Phone),
		Email: field(locked.Email, entered.Email, form.Email),
	}
	region := phone.RegionFor(string(currency))
	if numbered, national, ok := phone.Split(c.Phone.Value); ok {
		region, c.Phone.Value = numbered, national
	}
	c.Country = phoneCountry(region)
	return c
}

func phoneCountry(region string) pages.PhoneCountry {
	return pages.PhoneCountry{Region: region, Dial: strconv.Itoa(phone.DialCode(region))}
}

func (p *Pages) returned(w http.ResponseWriter, r *http.Request) {
	ctx, c := p.language(r)
	sessionID, err := publicid.Decode(publicid.Session, chi.URLParam(r, "session"))
	if err != nil {
		p.notFound(w, ctx, c)
		return
	}
	attemptID, err := publicid.Decode(publicid.Attempt, chi.URLParam(r, "attempt"))
	if err != nil {
		p.notFound(w, ctx, c)
		return
	}
	allowed, err := p.allowCheckout(r, sessionID)
	switch {
	case err != nil:
		log.Ctx(ctx).Error().Err(err).Msg("the bank's return could not be checked against the limits; the checkout continues the attempt itself")
	case !allowed:
		log.Ctx(ctx).Warn().Msg("the bank's return was over the checkout limit; the checkout continues the attempt itself")
	}
	ctx = payments.WithCaller(context.WithoutCancel(ctx), payments.Customer{SessionID: sessionID, Key: payments.OwnPage{}})
	if err := p.intents.RecordReturn(ctx, payments.RecordReturnRequest{ID: attemptID}); err != nil {
		log.Ctx(ctx).Warn().Err(err).Msg("the customer's return from the bank could not be saved; the attempt ends at its usual time")
	}
	if err == nil && allowed {
		if _, err := p.intents.ContinueAttempt(ctx, payments.ContinueAttemptRequest{ID: attemptID}); err != nil {
			log.Ctx(ctx).Warn().Err(err).Msg("continuing an attempt after the bank's return failed; the checkout continues it itself")
		}
	}
	view, err := p.sessions.View(ctx, payments.ViewCheckoutSessionRequest{ID: sessionID})
	if err != nil {
		p.failed(w, ctx, c, err)
		return
	}
	target := ""
	switch view.UIMode {
	case store.CheckoutUiModeHostedPage:
		target = keepLanguage(r, "/c/"+publicid.Encode(publicid.Session, sessionID), c)
	default:
		target = returnTarget(view.ReturnURL, sessionID)
	}
	p.render(w, ctx, http.StatusOK, nil, frameAncestors(view), pages.ReturnPage(pages.Return{
		Copy:      c,
		Assets:    p.assets.Paths,
		Target:    target,
		SessionID: publicid.Encode(publicid.Session, sessionID),
		AttemptID: publicid.Encode(publicid.Attempt, attemptID),
	}))
}

func (p *Pages) link(w http.ResponseWriter, r *http.Request) {
	ctx, c := p.language(r)
	linkID, err := publicid.Decode(publicid.Link, chi.URLParam(r, "link"))
	if err != nil {
		p.notFound(w, ctx, c)
		return
	}
	page, err := p.showLink(ctx, linkID)
	if err != nil {
		p.failed(w, ctx, c, err)
		return
	}
	amount, err := page.Amount.Display(page.Currency, c.Lang)
	if err != nil {
		p.failed(w, ctx, c, err)
		return
	}
	screen := linkScreen(page)
	card, err := linkCard(c, page, screen)
	if err != nil {
		p.failed(w, ctx, c, err)
		return
	}
	summary := pages.Summary{
		Legal:         p.legal,
		Merchant:      page.MerchantName,
		Description:   page.Description,
		Amount:        amount,
		TestMode:      page.TestMode,
		OtherLanguage: withLanguage(r.URL, c.Other()),
		ShareImage:    p.imageURL(c, "/l/"+publicid.Encode(publicid.Link, linkID), card),
	}
	if screen != pages.ScreenPay {
		p.render(w, ctx, http.StatusOK, nil, "'none'", pages.LinkPage(pages.Link{Copy: c, Assets: p.assets.Paths, Summary: summary, Screen: screen}))
		return
	}
	checkout := p.linkCheckout(c, summary, screen, page.Form, page.Currency)
	checkout.Data = pageData{
		Link:   keepLanguage(r, "/l/"+publicid.Encode(publicid.Link, linkID), c),
		Lang:   c.Lang.String(),
		Screen: screen,
		Text:   c.Texts(pages.HostedTexts),
	}
	p.render(w, ctx, http.StatusOK, nil, "'none'", pages.CheckoutPage(checkout))
}

func (p *Pages) linkCheckout(c pages.Copy, summary pages.Summary, screen pages.Screen, form payments.CustomerForm, currency money.Currency) pages.Checkout {
	return pages.Checkout{
		Copy:     c,
		Assets:   p.assets.Paths,
		Summary:  summary,
		Screen:   screen,
		Customer: customerFields(payments.CustomerDetails{}, payments.CustomerDetails{}, form, currency),
	}
}

func (p *Pages) linkPreview(w http.ResponseWriter, r *http.Request) {
	ctx, c := p.language(r)
	names, err := json.Marshal(money.Names(c.Lang))
	if err != nil {
		p.failed(w, ctx, c, err)
		return
	}
	query := r.URL.Query()
	fields, err := payments.CustomerFields{
		Name:  payments.Requirement(query.Get("name")),
		Email: payments.Requirement(query.Get("email")),
		Phone: payments.Requirement(query.Get("phone")),
	}.Clean()
	if err != nil {
		p.render(w, ctx, http.StatusUnprocessableEntity, nil, p.dashboard, pages.MessagePage(pages.Message{Copy: c, Legal: p.legal, Assets: p.assets.Paths, Title: c.T("error_generic")}))
		return
	}
	checkout := p.linkCheckout(c, pages.Summary{Legal: p.legal, OtherLanguage: withLanguage(r.URL, c.Other())}, pages.ScreenPay, fields.Form(), "")
	checkout.Preview = &pages.Preview{Origin: p.dashboard, CurrencyNames: string(names)}
	p.render(w, ctx, http.StatusOK, nil, p.dashboard, pages.CheckoutPage(checkout))
}

type openedLink struct {
	SessionID    string `json:"sessionId,omitempty"`
	ClientSecret string `json:"clientSecret,omitempty"`
	Key          string `json:"key,omitempty"`
	Element      string `json:"element,omitempty"`
	URL          string `json:"url,omitempty"`
	Other        string `json:"otherLanguage,omitempty"`
	Error        string `json:"error,omitempty"`
}

func (p *Pages) openLink(w http.ResponseWriter, r *http.Request) {
	ctx, c := p.language(r)
	if p.crossOrigin.Check(r) != nil {
		p.opened(w, ctx, http.StatusForbidden, openedLink{Error: c.T("error_generic")})
		return
	}
	linkID, err := publicid.Decode(publicid.Link, chi.URLParam(r, "link"))
	if err != nil {
		p.opened(w, ctx, http.StatusNotFound, openedLink{Error: c.T("not_found_body")})
		return
	}
	page, err := p.showLink(ctx, linkID)
	if err != nil {
		p.openFailed(w, ctx, err)
		return
	}
	ip, err := rpc.PeerIP(r.Context())
	if err != nil {
		p.openFailed(w, ctx, err)
		return
	}
	if !ratelimit.Allow(ratelimit.Check{Limiter: p.linkOpens, Key: ratelimit.IPKey(ip)}) {
		p.opened(w, ctx, http.StatusTooManyRequests, openedLink{Error: c.T("too_many_requests")})
		return
	}
	session, err := p.links.Open(payments.WithCaller(ctx, payments.Visitor{}), payments.OpenPaymentLinkRequest{ID: linkID})
	if perr := (*payments.Error)(nil); errors.As(err, &perr) && (perr.Reason == reason.NoActiveGateway || perr.Reason == reason.CurrencyNotAccepted) {
		p.opened(w, ctx, http.StatusConflict, openedLink{Error: c.F("unavailable_body", map[string]string{"merchant": page.MerchantName})})
		return
	}
	if err != nil {
		p.openFailed(w, ctx, err)
		return
	}
	key, err := encodeKey(payments.PublishableKey{AccountID: session.AccountID, Environment: session.Environment})
	if err != nil {
		p.openFailed(w, ctx, err)
		return
	}
	sessionID := publicid.Encode(publicid.Session, session.ID)
	p.opened(w, ctx, http.StatusOK, openedLink{
		SessionID:    sessionID,
		ClientSecret: session.ClientSecret,
		Key:          key,
		Element:      elementSource(pages.ScreenPay, sessionID, c.Lang.String(), true),
		URL:          keepLanguage(r, "/c/"+sessionID, c),
		Other:        withLanguage(&url.URL{Path: "/c/" + sessionID}, c.Other()),
	})
}

func (p *Pages) showLink(ctx context.Context, linkID uuid.UUID) (*payments.LinkPage, error) {
	return p.links.Show(payments.WithCaller(ctx, payments.Visitor{}), payments.ShowPaymentLinkRequest{ID: linkID})
}

func (p *Pages) openFailed(w http.ResponseWriter, ctx context.Context, err error) {
	code, message := apierr.Explain(ctx, err)
	p.opened(w, ctx, statusOf(code), openedLink{Error: message})
}

func (p *Pages) opened(w http.ResponseWriter, ctx context.Context, status int, answer openedLink) {
	h := w.Header()
	h.Set("Content-Type", "application/json")
	h.Set("Content-Language", i18n.Language(ctx).String())
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(answer); err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("answering a payment link's opening failed")
	}
}

func keepLanguage(r *http.Request, path string, c pages.Copy) string {
	target := &url.URL{Path: path}
	if r.URL.Query().Has("lang") {
		target.RawQuery = url.Values{"lang": {c.Lang.String()}}.Encode()
	}
	return target.String()
}

func (p *Pages) language(r *http.Request) (context.Context, pages.Copy) {
	tag := i18n.Language(r.Context())
	if asked := r.URL.Query().Get("lang"); asked != "" {
		tag = i18n.Match(asked)
	}
	return i18n.WithLanguage(r.Context(), tag), p.catalog.For(tag)
}

func (p *Pages) allowCheckout(r *http.Request, sessionID uuid.UUID) (bool, error) {
	ip, err := rpc.PeerIP(r.Context())
	if err != nil {
		return false, err
	}
	return ratelimit.Allow(
		ratelimit.Check{Limiter: p.limits.perSession, Key: sessionID.String()},
		ratelimit.Check{Limiter: p.limits.perIP, Key: ratelimit.IPKey(ip)},
	), nil
}

func (p *Pages) failed(w http.ResponseWriter, ctx context.Context, c pages.Copy, err error) {
	code, message := apierr.Explain(ctx, err)
	if code == connect.CodeNotFound {
		p.notFound(w, ctx, c)
		return
	}
	p.messageText(w, ctx, c, statusOf(code), c.T("error_generic"), message)
}

func (p *Pages) NotFound(w http.ResponseWriter, r *http.Request) {
	ctx, c := p.language(r)
	p.notFound(w, ctx, c)
}

func (p *Pages) notFound(w http.ResponseWriter, ctx context.Context, c pages.Copy) {
	p.render(w, ctx, http.StatusNotFound, nil, "'none'", pages.MessagePage(pages.Message{Copy: c, Legal: p.legal, Assets: p.assets.Paths, Title: c.T("not_found_title"), Body: c.T("not_found_body"), NotFound: true}))
}

func (p *Pages) tooMany(w http.ResponseWriter, ctx context.Context, c pages.Copy) {
	p.message(w, ctx, c, http.StatusTooManyRequests, "too_many_requests", "")
}

func (p *Pages) message(w http.ResponseWriter, ctx context.Context, c pages.Copy, status int, titleKey, bodyKey string) {
	body := ""
	if bodyKey != "" {
		body = c.T(bodyKey)
	}
	p.messageText(w, ctx, c, status, c.T(titleKey), body)
}

func (p *Pages) messageText(w http.ResponseWriter, ctx context.Context, c pages.Copy, status int, title, body string) {
	p.render(w, ctx, status, nil, "'none'", pages.MessagePage(pages.Message{Copy: c, Legal: p.legal, Assets: p.assets.Paths, Title: title, Body: body}))
}

func (p *Pages) render(w http.ResponseWriter, ctx context.Context, status int, origins []string, frameAncestors string, page templ.Component) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Language", i18n.Language(ctx).String())
	h.Set("Content-Security-Policy", contentSecurityPolicy(origins, frameAncestors))
	h.Set("Referrer-Policy", "same-origin")
	h.Set("Cache-Control", "no-store")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	switch frameAncestors {
	case "'none'":
		h.Set("X-Frame-Options", "DENY")
	case "'self'":
		h.Set("X-Frame-Options", "SAMEORIGIN")
	}
	w.WriteHeader(status)
	if err := page.Render(ctx, w); err != nil {
		log.Ctx(ctx).Error().Err(err).Msg("rendering a checkout page failed")
	}
}

func contentSecurityPolicy(origins []string, frameAncestors string) string {
	gateway := ""
	for _, o := range origins {
		if u, err := url.Parse(o); err == nil && u.Scheme == "https" && u.Host != "" && u.Path == "" {
			gateway += " " + u.Scheme + "://" + u.Host
		}
	}
	return strings.Join([]string{
		"default-src 'none'",
		"script-src 'self'" + gateway,
		"connect-src 'self'" + gateway,
		"style-src 'self'",
		"font-src 'self'",
		"img-src 'self' data:",
		"frame-src 'self' https:",
		"form-action 'self' https:",
		"frame-ancestors " + frameAncestors,
		"base-uri 'none'",
	}, "; ")
}

func statusOf(code connect.Code) int {
	switch code {
	case connect.CodeNotFound:
		return http.StatusNotFound
	case connect.CodeInvalidArgument:
		return http.StatusUnprocessableEntity
	case connect.CodeFailedPrecondition:
		return http.StatusConflict
	case connect.CodeResourceExhausted:
		return http.StatusTooManyRequests
	case connect.CodeUnavailable:
		return http.StatusServiceUnavailable
	case connect.CodeUnauthenticated:
		return http.StatusUnauthorized
	default:
		return http.StatusInternalServerError
	}
}

func withLanguage(current *url.URL, tag language.Tag) string {
	query := current.Query()
	query.Set("lang", tag.String())
	out := url.URL{Path: current.Path, RawQuery: query.Encode()}
	return out.String()
}

func acceptHeader(r *http.Request) string {
	value := r.Header.Get("Accept")
	if value == "" || len(value) > maxAcceptHeader {
		return plainAcceptValue
	}
	for _, ch := range value {
		if ch < ' ' || ch > '~' {
			return plainAcceptValue
		}
	}
	return value
}

func reportMissingText(lang language.Tag, key string, found bool) {
	if !found {
		log.Error().Str("lang", lang.String()).Str("key", key).Msg("a checkout page asked for a text its copy does not have; the page shows the key instead")
	}
}

func returnTarget(returnURL string, sessionID uuid.UUID) string {
	return strings.ReplaceAll(returnURL, "{CHECKOUT_SESSION_ID}", publicid.Encode(publicid.Session, sessionID))
}
