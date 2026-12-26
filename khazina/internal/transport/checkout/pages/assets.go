package pages

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"mime"
	"net/http"
	"path"
	"strings"
	"time"
)

//go:embed assets/*
var assetFiles embed.FS

const (
	AssetPrefix  = "/assets/"
	AssetVersion = "v1"
)

type asset struct {
	contentType string
	etag        string
	body        []byte
	gzipped     []byte
}

func newAsset(name string, body []byte) (asset, error) {
	sum := sha256.Sum256(body)
	a := asset{contentType: contentType(name), etag: hex.EncodeToString(sum[:16]), body: body}
	if strings.HasSuffix(name, ".woff2") {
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
		"element.css":  {&s.Paths.CardStyle, []string{"base.css", "card.css"}},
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
	return s, nil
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
