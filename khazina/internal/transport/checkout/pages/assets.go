package pages

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"mime"
	"net/http"
	"path"
	"strings"
)

//go:embed assets/*
var assetFiles embed.FS

const AssetPrefix = "/assets/"

type asset struct {
	contentType string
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
		ext := path.Ext(name)
		served := AssetPrefix + strings.TrimSuffix(name, ext) + "." + hex.EncodeToString(sum[:6]) + ext
		s.byPath[served] = asset{contentType: mime.TypeByExtension(ext), body: body}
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
	w.Header().Set("Content-Type", a.contentType)
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(a.body)
}
