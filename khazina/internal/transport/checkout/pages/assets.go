package pages

import (
	"bytes"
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
}

type AssetServer struct {
	Paths  Assets
	byPath map[string]asset
}

func LoadAssets() (*AssetServer, error) {
	s := &AssetServer{byPath: map[string]asset{}}
	names := map[string]*string{
		"checkout.css": &s.Paths.Style,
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
		sum := sha256.Sum256(body)
		served := AssetPrefix + AssetVersion + "/" + name
		s.byPath[served] = asset{
			contentType: contentType(name),
			etag:        `"` + hex.EncodeToString(sum[:16]) + `"`,
			body:        body,
		}
		*slot = served
	}
	s.Paths.Fonts = map[string]string{}
	for _, name := range []string{"plex-arabic-400.woff2", "plex-arabic-600.woff2"} {
		body, err := assetFiles.ReadFile("assets/" + name)
		if err != nil {
			return nil, fmt.Errorf("read the checkout font %s: %w", name, err)
		}
		sum := sha256.Sum256(body)
		served := AssetPrefix + AssetVersion + "/" + name
		s.byPath[served] = asset{contentType: contentType(name), etag: `"` + hex.EncodeToString(sum[:16]) + `"`, body: body}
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
	h.Set("ETag", a.etag)
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(a.body))
}
