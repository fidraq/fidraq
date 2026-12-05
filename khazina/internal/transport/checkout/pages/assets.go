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
		"checkout.js":  &s.Paths.Checkout,
		"return.js":    &s.Paths.Return,
	}
	for name, slot := range names {
		body, err := assetFiles.ReadFile("assets/" + name)
		if err != nil {
			return nil, fmt.Errorf("read the checkout asset %s: %w", name, err)
		}
		sum := sha256.Sum256(body)
		served := AssetPrefix + AssetVersion + "/" + name
		s.byPath[served] = asset{
			contentType: mime.TypeByExtension(path.Ext(name)),
			etag:        `"` + hex.EncodeToString(sum[:16]) + `"`,
			body:        body,
		}
		*slot = served
	}
	return s, nil
}

func (s *AssetServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a, ok := s.byPath[r.URL.Path]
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
