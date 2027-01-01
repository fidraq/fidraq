package checkout

import (
	"bytes"
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/rs/zerolog/log"
	"golang.org/x/sync/singleflight"

	"github.com/fidraq/fidraq/khazina/internal/payments"
	"github.com/fidraq/fidraq/khazina/internal/payments/store"
	"github.com/fidraq/fidraq/khazina/internal/pkg/money"
	"github.com/fidraq/fidraq/khazina/internal/pkg/publicid"
	"github.com/fidraq/fidraq/khazina/internal/transport/apierr"
	"github.com/fidraq/fidraq/khazina/internal/transport/checkout/linkimage"
	"github.com/fidraq/fidraq/khazina/internal/transport/checkout/pages"
	"github.com/fidraq/fidraq/khazina/internal/transport/ratelimit"
	"github.com/fidraq/fidraq/khazina/internal/transport/rpc"
)

const (
	keptImages            = 512
	imageFetchesPerMinute = 120
)

type images struct {
	renderer *linkimage.Renderer
	build    string
	fetches  *ratelimit.Limiter
	drawing  singleflight.Group
	mu       sync.Mutex
	order    *list.List
	drawn    map[string]*list.Element
}

type drawnImage struct {
	key  string
	body []byte
}

func newImages(now func() time.Time) (*images, error) {
	r, err := linkimage.NewRenderer()
	if err != nil {
		return nil, err
	}
	build, err := buildOf()
	if err != nil {
		return nil, err
	}
	return &images{renderer: r, build: build, fetches: ratelimit.New(imageFetchesPerMinute, trackedKeys, now), order: list.New(), drawn: map[string]*list.Element{}}, nil
}

func buildOf() (string, error) {
	path, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("find the running program: %w", err)
	}
	f, err := os.Open(path)
	if err != nil {
		return "", fmt.Errorf("read the running program: %w", err)
	}
	sum := sha256.New()
	_, err = io.Copy(sum, f)
	if closed := f.Close(); err == nil {
		err = closed
	}
	if err != nil {
		return "", fmt.Errorf("read the running program: %w", err)
	}
	return hex.EncodeToString(sum.Sum(nil)), nil
}

func (i *images) fingerprint(card linkimage.Card) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%s\n%#v", i.build, card))
	return hex.EncodeToString(sum[:8])
}

func (i *images) cached(key string) ([]byte, bool) {
	i.mu.Lock()
	defer i.mu.Unlock()
	e, ok := i.drawn[key]
	if !ok {
		return nil, false
	}
	i.order.MoveToFront(e)
	return e.Value.(drawnImage).body, true
}

func (i *images) keep(key string, body []byte) {
	i.mu.Lock()
	defer i.mu.Unlock()
	if _, ok := i.drawn[key]; ok {
		return
	}
	i.drawn[key] = i.order.PushFront(drawnImage{key: key, body: body})
	for i.order.Len() > keptImages {
		oldest := i.order.Back()
		i.order.Remove(oldest)
		delete(i.drawn, oldest.Value.(drawnImage).key)
	}
}

func (i *images) get(key string, card linkimage.Card) ([]byte, error) {
	if body, ok := i.cached(key); ok {
		return body, nil
	}
	body, err, _ := i.drawing.Do(key, func() (any, error) {
		if body, ok := i.cached(key); ok {
			return body, nil
		}
		body, err := i.renderer.Render(card)
		if err != nil {
			return nil, err
		}
		i.keep(key, body)
		return body, nil
	})
	if err != nil {
		return nil, err
	}
	return body.([]byte), nil
}

type offer struct {
	merchant    string
	amount      money.MinorAmount
	currency    money.Currency
	description string
	testMode    bool
}

func cardOf(c pages.Copy, o offer, screen pages.Screen) (linkimage.Card, error) {
	whole, fraction, err := o.amount.Digits(o.currency)
	if err != nil {
		return linkimage.Card{}, err
	}
	look := screen.Look()
	card := linkimage.Card{
		Merchant:    o.merchant,
		Whole:       whole,
		Fraction:    fraction,
		Currency:    o.currency.Name(c.Lang),
		Description: o.description,
		Pay:         strings.TrimRight(c.T("share_description"), "."),
		Tone:        look.Tone,
		Icon:        look.Icon,
		Powered:     c.T("powered_by"),
		RTL:         c.Dir() == "rtl",
		Language:    c.Lang.String(),
	}
	if look.Title != "" {
		card.Message = c.T(look.Title)
	}
	if o.testMode {
		card.Badge = c.T("test_mode")
	}
	return card, nil
}

func linkCard(c pages.Copy, page *payments.LinkPage, screen pages.Screen) (linkimage.Card, error) {
	return cardOf(c, offer{page.MerchantName, page.Amount, page.Currency, page.Description, page.TestMode}, screen)
}

func sessionCard(c pages.Copy, view *payments.CheckoutView) (linkimage.Card, error) {
	return cardOf(c, offer{view.MerchantName, view.Amount, view.Currency, view.Description, view.TestMode}, screenOf(view))
}

func (p *Pages) imageURL(c pages.Copy, path string, card linkimage.Card) string {
	query := url.Values{"lang": {c.Lang.String()}, "v": {p.images.fingerprint(card)}}
	return p.origin + path + "/image.png?" + query.Encode()
}

func (p *Pages) allowImage(w http.ResponseWriter, r *http.Request) bool {
	ip, err := rpc.PeerIP(r.Context())
	if err != nil {
		p.imageFailed(w, r.Context(), err)
		return false
	}
	if !p.images.fetches.Allow(ratelimit.IPKey(ip)) {
		imageError(w, http.StatusTooManyRequests)
		return false
	}
	return true
}

func imageError(w http.ResponseWriter, status int) {
	h := w.Header()
	h.Set("Content-Type", "text/plain; charset=utf-8")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, http.StatusText(status)+"\n")
}

func (p *Pages) imageFailed(w http.ResponseWriter, ctx context.Context, err error) {
	code, _ := apierr.Explain(ctx, err)
	status := statusOf(code)
	if status >= http.StatusInternalServerError {
		log.Ctx(ctx).Error().Err(err).Msg("drawing a link image failed")
	}
	imageError(w, status)
}

func (p *Pages) linkImage(w http.ResponseWriter, r *http.Request) {
	if !p.allowImage(w, r) {
		return
	}
	ctx, c := p.language(r)
	linkID, err := publicid.Decode(publicid.Link, chi.URLParam(r, "link"))
	if err != nil {
		imageError(w, http.StatusNotFound)
		return
	}
	page, err := p.links.Show(payments.WithCaller(ctx, payments.Visitor{}), payments.ShowPaymentLinkRequest{ID: linkID})
	if err != nil {
		p.imageFailed(w, ctx, err)
		return
	}
	card, err := linkCard(c, page, linkScreen(page))
	if err != nil {
		p.imageFailed(w, ctx, err)
		return
	}
	p.sendImage(w, r, ctx, card)
}

func (p *Pages) sessionImage(w http.ResponseWriter, r *http.Request) {
	if !p.allowImage(w, r) {
		return
	}
	ctx, c := p.language(r)
	sessionID, err := publicid.Decode(publicid.Session, chi.URLParam(r, "session"))
	if err != nil {
		imageError(w, http.StatusNotFound)
		return
	}
	view, err := p.sessions.View(payments.WithCaller(ctx, payments.Customer{SessionID: sessionID, Key: payments.OwnPage{}}), payments.ViewCheckoutSessionRequest{ID: sessionID})
	if err != nil {
		p.imageFailed(w, ctx, err)
		return
	}
	if view.UIMode != store.CheckoutUiModeHostedPage {
		imageError(w, http.StatusNotFound)
		return
	}
	card, err := sessionCard(c, view)
	if err != nil {
		p.imageFailed(w, ctx, err)
		return
	}
	p.sendImage(w, r, ctx, card)
}

func (p *Pages) sendImage(w http.ResponseWriter, r *http.Request, ctx context.Context, card linkimage.Card) {
	key := p.images.fingerprint(card)
	body, err := p.images.get(key, card)
	if err != nil {
		p.imageFailed(w, ctx, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", "image/png")
	h.Set("ETag", `"`+key+`"`)
	h.Set("Cache-Control", "public, max-age=300")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
}
