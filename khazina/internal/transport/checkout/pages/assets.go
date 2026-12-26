package pages

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/fidraq/fidraq/khazina/internal/pkg/phone"
)

//go:embed assets/*
var assetFiles embed.FS

const (
	AssetPrefix  = "/assets/"
	AssetVersion = "v1"
)

type asset struct {
	immutable   bool
	contentType string
	etag        string
	body        []byte
	gzipped     []byte
}

func newAsset(name string, body []byte) (asset, error) {
	sum := sha256.Sum256(body)
	a := asset{contentType: contentType(name), etag: hex.EncodeToString(sum[:16]), body: body}
	if strings.HasSuffix(name, ".woff2") || strings.HasSuffix(name, ".png") {
		return a, nil
	}
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return asset{}, err
	}
	if _, err := zw.Write(body); err != nil {
		return asset{}, err
	}
	if err := zw.Close(); err != nil {
		return asset{}, err
	}
	if buf.Len() < len(body) {
		a.gzipped = buf.Bytes()
	}
	return a, nil
}

type AssetServer struct {
	Paths  Assets
	byPath map[string]asset
}

func LoadAssets() (*AssetServer, error) {
	s := &AssetServer{byPath: map[string]asset{}}
	names := map[string]*string{
		"fidraq.js":    &s.Paths.Fidraq,
		"fidraq.d.ts":  &s.Paths.Types,
		"hosted.js":    &s.Paths.Hosted,
		"element.js":   &s.Paths.Element,
		"challenge.js": &s.Paths.Challenge,
		"return.js":    &s.Paths.Return,
		"preview.js":   &s.Paths.Preview,
		"refused.js":   &s.Paths.Refused,
		"phone.js":     &s.Paths.Phone,
	}
	for name, slot := range names {
		body, err := assetFiles.ReadFile("assets/" + name)
		if err != nil {
			return nil, fmt.Errorf("read the checkout asset %s: %w", name, err)
		}
		served := AssetPrefix + AssetVersion + "/" + name
		if s.byPath[served], err = newAsset(name, body); err != nil {
			return nil, fmt.Errorf("compress the checkout asset %s: %w", name, err)
		}
		*slot = served
	}
	for name, bundle := range map[string]struct {
		slot  *string
		parts []string
	}{
		"checkout.css": {&s.Paths.Style, []string{"base.css", "page.css"}},
		"element.css":  {&s.Paths.CardStyle, []string{"base.css", "card.css", "fields.css"}},
	} {
		var body []byte
		for _, part := range bundle.parts {
			raw, err := assetFiles.ReadFile("assets/" + part)
			if err != nil {
				return nil, fmt.Errorf("read the checkout style %s: %w", part, err)
			}
			body = append(append(body, raw...), '\n')
		}
		served := AssetPrefix + AssetVersion + "/" + name
		var err error
		if s.byPath[served], err = newAsset(name, body); err != nil {
			return nil, fmt.Errorf("compress the checkout style %s: %w", name, err)
		}
		*bundle.slot = served
	}
	s.Paths.Fonts = map[string]string{}
	for _, name := range []string{"plex-arabic-400.woff2", "plex-arabic-600.woff2"} {
		body, err := assetFiles.ReadFile("assets/" + name)
		if err != nil {
			return nil, fmt.Errorf("read the checkout font %s: %w", name, err)
		}
		served := AssetPrefix + AssetVersion + "/" + name
		if s.byPath[served], err = newAsset(name, body); err != nil {
			return nil, fmt.Errorf("load the checkout font %s: %w", name, err)
		}
		s.Paths.Fonts[name] = served
	}
	if err := s.loadPhones(); err != nil {
		return nil, err
	}
	return s, nil
}

func (s *AssetServer) loadPhones() error {
	table, err := phone.ClientTable()
	if err != nil {
		return fmt.Errorf("read the phone country table: %w", err)
	}
	body, err := json.Marshal(table)
	if err != nil {
		return fmt.Errorf("write the phone country table: %w", err)
	}
	s.Paths.Phones = AssetPrefix + AssetVersion + "/phones.json"
	if s.byPath[s.Paths.Phones], err = newAsset("phones.json", body); err != nil {
		return fmt.Errorf("compress the phone country table: %w", err)
	}
	flags, err := fs.Glob(assetFiles, "assets/flags/*.png")
	if err != nil {
		return err
	}
	set := sha256.New()
	bodies := map[string][]byte{}
	for _, name := range flags {
		body, err := assetFiles.ReadFile(name)
		if err != nil {
			return fmt.Errorf("read the flag %s: %w", name, err)
		}
		set.Write([]byte(path.Base(name)))
		set.Write(body)
		bodies[path.Base(name)] = body
	}
	for _, region := range phone.Regions() {
		if _, ok := bodies[strings.ToLower(region)+".png"]; !ok {
			return fmt.Errorf("the phone country %s has no flag in assets/flags: run mise run gen:flags", region)
		}
	}
	s.Paths.Flags = AssetPrefix + "flags/" + hex.EncodeToString(set.Sum(nil)[:6]) + "/"
	for name, body := range bodies {
		a, err := newAsset(name, body)
		if err != nil {
			return err
		}
		a.immutable = true
		s.byPath[s.Paths.Flags+name] = a
	}
	return nil
}

func (s *AssetServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.serve(w, r, r.URL.Path)
}

func (s *AssetServer) SDK() http.Handler {
	return s.public(s.Paths.Fidraq)
}

func (s *AssetServer) SDKTypes() http.Handler {
	return s.public(s.Paths.Types)
}

func (s *AssetServer) public(name string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Cross-Origin-Resource-Policy", "cross-origin")
		s.serve(w, r, name)
	})
}

func contentType(name string) string {
	if strings.HasSuffix(name, ".d.ts") {
		return "application/typescript; charset=utf-8"
	}
	if strings.HasSuffix(name, ".woff2") {
		return "font/woff2"
	}
	return mime.TypeByExtension(path.Ext(name))
}

func (s *AssetServer) serve(w http.ResponseWriter, r *http.Request, name string) {
	a, ok := s.byPath[name]
	if !ok {
		http.NotFound(w, r)
		return
	}
	h := w.Header()
	h.Set("Content-Type", a.contentType)
	h.Set("Cache-Control", "no-cache")
	if a.immutable {
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	h.Set("X-Content-Type-Options", "nosniff")
	body, etag := a.body, `"`+a.etag+`"`
	if a.gzipped != nil {
		h.Add("Vary", "Accept-Encoding")
		if acceptsGzip(r.Header.Values("Accept-Encoding")) {
			body, etag = a.gzipped, `"`+a.etag+`-gzip"`
			h.Set("Content-Encoding", "gzip")
		}
	}
	h.Set("ETag", etag)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(body))
}

func acceptsGzip(values []string) bool {
	for _, value := range values {
		for _, part := range strings.Split(value, ",") {
			coding, params, _ := strings.Cut(strings.TrimSpace(part), ";")
			if !strings.EqualFold(strings.TrimSpace(coding), "gzip") {
				continue
			}
			q := strings.ReplaceAll(strings.TrimSpace(params), " ", "")
			return q != "q=0" && q != "q=0.0" && q != "q=0.00" && q != "q=0.000"
		}
	}
	return false
}
