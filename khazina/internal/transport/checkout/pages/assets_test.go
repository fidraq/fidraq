package pages

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
)

func fetchAsset(t *testing.T, s *AssetServer, name string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodGet, name, nil)
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func TestAssetsAreSentCompressedToBrowsersThatAcceptIt(t *testing.T) {
	s, err := LoadAssets()
	require.NoError(t, err)
	raw, err := assetFiles.ReadFile("assets/element.js")
	require.NoError(t, err)

	plain := fetchAsset(t, s, s.Paths.Element, nil)
	require.Equal(t, http.StatusOK, plain.Code)
	require.Empty(t, plain.Header().Get("Content-Encoding"))
	require.Equal(t, "Accept-Encoding", plain.Header().Get("Vary"))
	require.Equal(t, raw, plain.Body.Bytes())

	zipped := fetchAsset(t, s, s.Paths.Element, map[string]string{"Accept-Encoding": "gzip, deflate, br, zstd"})
	require.Equal(t, http.StatusOK, zipped.Code)
	require.Equal(t, "gzip", zipped.Header().Get("Content-Encoding"))
	require.Less(t, zipped.Body.Len(), len(raw)/2)
	require.NotEqual(t, plain.Header().Get("ETag"), zipped.Header().Get("ETag"))
	zr, err := gzip.NewReader(bytes.NewReader(zipped.Body.Bytes()))
	require.NoError(t, err)
	unzipped, err := io.ReadAll(zr)
	require.NoError(t, err)
	require.Equal(t, raw, unzipped)

	again := fetchAsset(t, s, s.Paths.Element, map[string]string{"Accept-Encoding": "gzip", "If-None-Match": zipped.Header().Get("ETag")})
	require.Equal(t, http.StatusNotModified, again.Code)

	refused := fetchAsset(t, s, s.Paths.Element, map[string]string{"Accept-Encoding": "gzip;q=0, br"})
	require.Empty(t, refused.Header().Get("Content-Encoding"))
	require.Equal(t, raw, refused.Body.Bytes())

	font := fetchAsset(t, s, s.Paths.Fonts["plex-arabic-400.woff2"], map[string]string{"Accept-Encoding": "gzip"})
	require.Empty(t, font.Header().Get("Content-Encoding"))
	require.Empty(t, font.Header().Get("Vary"))
}
