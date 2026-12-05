package checkout

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"connectrpc.com/connect/v2"
	"github.com/a-h/templ"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/rs/zerolog/log"
	"golang.org/x/text/language"
	"google.golang.org/protobuf/encoding/protojson"

	"github.com/fidraq/fidraq/khazina/internal/i18n"
	"github.com/fidraq/fidraq/khazina/internal/payments"
	"github.com/fidraq/fidraq/khazina/internal/pkg/money"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/store"
	"github.com/fidraq/fidraq/khazina/internal/transport/apierr"
	"github.com/fidraq/fidraq/khazina/internal/transport/checkout/pages"
	"github.com/fidraq/fidraq/khazina/internal/transport/ratelimit"
	"github.com/fidraq/fidraq/khazina/internal/transport/rpc"
)

const (
	maxLinkForm      = 16 << 10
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
	}, nil
}

func (p *Pages) Mount(r chi.Router) {
	r.Get("/c/{session}", p.checkout)
	r.Get("/c/{session}/attempts/{attempt}/return", p.returned)
	r.Post("/c/{session}/attempts/{attempt}/return", p.returned)
	r.Get("/l/{link}", p.link)
	r.Post("/l/{link}", p.openLink)
	r.Method(http.MethodGet, pages.AssetPrefix+"*", p.assets)
	r.Method(http.MethodHead, pages.AssetPrefix+"*", p.assets)
}

type pageData struct {
	SessionID    string            `json:"sessionId"`
	IntentID     string            `json:"intentId"`
	Lang         string            `json:"lang"`
	AcceptHeader string            `json:"acceptHeader"`
	Screen       pages.Screen      `json:"screen"`
	Attempt      json.RawMessage   `json:"attempt"`
	Text         map[string]string `json:"text"`
}

func (p *Pages) checkout(w http.ResponseWriter, r *http.Request) {
	ctx, c := p.language(r)
	sessionID, err := publicid.Decode(publicid.Session, chi.URLParam(r, "session"))
	if err != nil {
		p.notFound(w, ctx, c)
		return
	}
	allowed, err := p.allowCheckout(r, sessionID)
	if err != nil {
		p.failed(w, ctx, c, err)
		return
	}
	if !allowed {
		p.tooMany(w, ctx, c)
		return
	}
	ctx = payments.WithCaller(ctx, payments.Customer{SessionID: sessionID})
	view, err := p.sessions.View(ctx, payments.ViewCheckoutSessionRequest{ID: sessionID})
	if err != nil {
		p.failed(w, ctx, c, err)
		return
	}
	shown := view.ActiveAttempt
	if shown == nil && view.Status == store.CheckoutSessionStatusOpen {
		shown = p.askedFor(ctx, r)
	}
	attempt, err := attemptJSON(shown)
	if err != nil {
		p.failed(w, ctx, c, err)
		return
	}
	amount, err := amountOf(view.Amount, view.Currency)
	if err != nil {
		p.failed(w, ctx, c, err)
		return
	}
	screen := screenOf(view, shown)
	sessionPublic := publicid.Encode(publicid.Session, view.SessionID)
	p.render(w, ctx, http.StatusOK, view.ClientOrigins, "'none'", pages.CheckoutPage(pages.Checkout{
		Copy:   c,
		Assets: p.assets.Paths,
		Summary: pages.Summary{
			Merchant:      view.MerchantName,
			Description:   view.Description,
			Amount:        amount,
			Sandbox:       view.Sandbox,
			OtherLanguage: withLanguage(r.URL, c.Other()),
		},
		Screen:   screen,
		Customer: customerFields(view.Customer, view.Entered),
		Brands:   pages.Brands(view.CardBrands),
		Data: pageData{
			SessionID:    sessionPublic,
			IntentID:     publicid.Encode(publicid.Intent, view.IntentID),
			Lang:         c.Lang.String(),
			AcceptHeader: acceptHeader(r),
			Screen:       screen,
			Attempt:      attempt,
			Text:         c.Texts(),
		},
	}))
}

func (p *Pages) askedFor(ctx context.Context, r *http.Request) *payments.CheckoutAttempt {
	raw := r.URL.Query().Get("attempt")
	if raw == "" {
		return nil
	}
	id, err := publicid.Decode(publicid.Attempt, raw)
	if err != nil {
		return nil
	}
	attempt, err := p.intents.GetAttempt(ctx, payments.GetAttemptRequest{ID: id})
	if err != nil {
		return nil
	}
	return attempt
}

func screenOf(view *payments.CheckoutView, shown *payments.CheckoutAttempt) pages.Screen {
	switch view.Status {
	case store.CheckoutSessionStatusComplete:
		return pages.ScreenPaid
	case store.CheckoutSessionStatusExpired:
		return pages.ScreenSessionExpired
	case store.CheckoutSessionStatusCanceled:
		return pages.ScreenSessionCanceled
	}
	switch {
	case shown != nil:
		return pages.ScreenAttempt
	case len(view.Methods) == 0:
		return pages.ScreenUnavailable
	default:
		return pages.ScreenPay
	}
}

func attemptJSON(a *payments.CheckoutAttempt) (json.RawMessage, error) {
	if a == nil {
		return nil, nil
	}
	out, err := toAttempt(a)
	if err != nil {
		return nil, err
	}
	raw, err := protojson.Marshal(out)
	if err != nil {
		return nil, fmt.Errorf("encode the attempt for the page: %w", err)
	}
	return raw, nil
}

func customerFields(locked, entered payments.CustomerDetails) pages.Customer {
	field := func(lockedValue, enteredValue string) pages.Field {
		if lockedValue != "" {
			return pages.Field{Value: lockedValue, Locked: true}
		}
		return pages.Field{Value: enteredValue}
	}
	return pages.Customer{
		Name:  field(locked.Name, entered.Name),
		Phone: field(locked.Phone, entered.Phone),
		Email: field(locked.Email, entered.Email),
	}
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
	switch allowed, err := p.allowCheckout(r, sessionID); {
	case err != nil:
		log.Ctx(ctx).Error().Err(err).Msg("the bank's return could not be checked against the limits; the checkout continues the attempt itself")
	case !allowed:
		log.Ctx(ctx).Warn().Msg("the bank's return was over the checkout limit; the checkout continues the attempt itself")
	default:
		ctx := payments.WithCaller(ctx, payments.Customer{SessionID: sessionID})
		if _, err := p.intents.ContinueAttempt(ctx, payments.ContinueAttemptRequest{ID: attemptID}); err != nil {
			log.Ctx(ctx).Warn().Err(err).Msg("continuing an attempt after the bank's return failed; the checkout continues it itself")
		}
	}
	target := &url.URL{Path: "/c/" + publicid.Encode(publicid.Session, sessionID)}
	query := url.Values{"attempt": {publicid.Encode(publicid.Attempt, attemptID)}}
	if r.URL.Query().Has("lang") {
		query.Set("lang", c.Lang.String())
	}
	target.RawQuery = query.Encode()
	p.render(w, ctx, http.StatusOK, nil, "'self'", pages.ReturnPage(pages.Return{
		Copy:      c,
		Assets:    p.assets.Paths,
		Target:    target.String(),
		SessionID: publicid.Encode(publicid.Session, sessionID),
		AttemptID: publicid.Encode(publicid.Attempt, attemptID),
	}))
}

func (p *Pages) link(w http.ResponseWriter, r *http.Request) {
	ctx, c := p.language(r)
	page, linkID, ok := p.showLink(w, r, ctx, c)
	if !ok {
		return
	}
	p.renderLink(w, r, ctx, c, http.StatusOK, page, linkID, pages.LinkForm{}, "")
}

func (p *Pages) openLink(w http.ResponseWriter, r *http.Request) {
	ctx, c := p.language(r)
	if p.crossOrigin.Check(r) != nil {
		p.message(w, ctx, c, http.StatusForbidden, "error_generic", "")
		return
	}
	page, linkID, ok := p.showLink(w, r, ctx, c)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxLinkForm)
	if err := r.ParseForm(); err != nil {
		p.renderLink(w, r, ctx, c, http.StatusBadRequest, page, linkID, pages.LinkForm{}, c.T("error_generic"))
		return
	}
	form := pages.LinkForm{
		Name:  r.PostForm.Get("name"),
		Phone: r.PostForm.Get("phone"),
		Email: r.PostForm.Get("email"),
	}
	ip, err := rpc.PeerIP(r.Context())
	if err != nil {
		p.failed(w, ctx, c, err)
		return
	}
	if !ratelimit.Allow(ratelimit.Check{Limiter: p.linkOpens, Key: ratelimit.IPKey(ip)}) {
		p.renderLink(w, r, ctx, c, http.StatusTooManyRequests, page, linkID, form, c.T("too_many_requests"))
		return
	}
	session, err := p.links.Open(payments.WithCaller(ctx, payments.Visitor{}), payments.OpenPaymentLinkRequest{
		ID:       linkID,
		Customer: payments.CustomerDetails{Name: form.Name, Phone: form.Phone, Email: form.Email},
	})
	if err != nil {
		code, message := apierr.Explain(ctx, err)
		p.renderLink(w, r, ctx, c, statusOf(code), page, linkID, form, message)
		return
	}
	target := &url.URL{Path: "/c/" + publicid.Encode(publicid.Session, session.ID)}
	if r.URL.Query().Has("lang") {
		target.RawQuery = url.Values{"lang": {c.Lang.String()}}.Encode()
	}
	http.Redirect(w, r, target.String(), http.StatusSeeOther)
}

func (p *Pages) showLink(w http.ResponseWriter, r *http.Request, ctx context.Context, c pages.Copy) (*payments.LinkPage, uuid.UUID, bool) {
	linkID, err := publicid.Decode(publicid.Link, chi.URLParam(r, "link"))
	if err != nil {
		p.notFound(w, ctx, c)
		return nil, uuid.Nil, false
	}
	page, err := p.links.Show(payments.WithCaller(ctx, payments.Visitor{}), payments.ShowPaymentLinkRequest{ID: linkID})
	if err != nil {
		p.failed(w, ctx, c, err)
		return nil, uuid.Nil, false
	}
	return page, linkID, true
}

func (p *Pages) renderLink(w http.ResponseWriter, r *http.Request, ctx context.Context, c pages.Copy, status int, page *payments.LinkPage, linkID uuid.UUID, form pages.LinkForm, problem string) {
	amount, err := amountOf(page.Amount, page.Currency)
	if err != nil {
		p.failed(w, ctx, c, err)
		return
	}
	action := &url.URL{Path: "/l/" + publicid.Encode(publicid.Link, linkID)}
	if r.URL.Query().Has("lang") {
		action.RawQuery = url.Values{"lang": {c.Lang.String()}}.Encode()
	}
	p.render(w, ctx, status, nil, "'none'", pages.LinkPage(pages.Link{
		Copy:   c,
		Assets: p.assets.Paths,
		Summary: pages.Summary{
			Merchant:      page.MerchantName,
			Description:   page.Description,
			Amount:        amount,
			Sandbox:       page.Sandbox,
			OtherLanguage: withLanguage(r.URL, c.Other()),
		},
		Available: page.Available,
		Form:      form,
		Error:     problem,
		Action:    action.String(),
	}))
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

func (p *Pages) notFound(w http.ResponseWriter, ctx context.Context, c pages.Copy) {
	p.message(w, ctx, c, http.StatusNotFound, "not_found_title", "not_found_body")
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
	p.render(w, ctx, status, nil, "'none'", pages.MessagePage(pages.Message{Copy: c, Assets: p.assets.Paths, Title: title, Body: body}))
}

func (p *Pages) render(w http.ResponseWriter, ctx context.Context, status int, origins []string, frameAncestors string, page templ.Component) {
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Language", i18n.Language(ctx).String())
	h.Set("Content-Security-Policy", contentSecurityPolicy(origins, frameAncestors))
	h.Set("Referrer-Policy", "same-origin")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	if frameAncestors == "'none'" {
		h.Set("X-Frame-Options", "DENY")
	} else {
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

func amountOf(amount money.MinorAmount, currency money.Currency) (string, error) {
	formatted, err := amount.Format(currency)
	if err != nil {
		return "", err
	}
	return formatted + " " + string(currency), nil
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
