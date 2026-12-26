package pages

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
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

func TestEachFlagIsItsOwnFileCachedForAYearAndTheTableNamesEveryCountry(t *testing.T) {
	s, err := LoadAssets()
	require.NoError(t, err)
	require.Regexp(t, `^/assets/flags/[0-9a-f]{12}/$`, s.Paths.Flags)

	flag := fetchAsset(t, s, s.Paths.Flags+"sa.png", map[string]string{"Accept-Encoding": "gzip"})
	require.Equal(t, http.StatusOK, flag.Code)
	require.Equal(t, "image/png", flag.Header().Get("Content-Type"))
	require.Equal(t, "public, max-age=31536000, immutable", flag.Header().Get("Cache-Control"), "a flag's address changes with its bytes, so browsers keep it")
	require.Empty(t, flag.Header().Get("Content-Encoding"), "a PNG is already compressed")
	require.Less(t, flag.Body.Len(), 2048)
	require.Equal(t, http.StatusNotFound, fetchAsset(t, s, "/assets/flags/000000000000/sa.png", nil).Code)

	table := fetchAsset(t, s, s.Paths.Phones, nil)
	require.Equal(t, http.StatusOK, table.Code)
	require.Equal(t, "no-cache", table.Header().Get("Cache-Control"))
	var got struct {
		Regions map[string]int      `json:"regions"`
		Shared  map[string][]string `json:"shared"`
		Leading map[string]string   `json:"leading"`
	}
	require.NoError(t, json.Unmarshal(table.Body.Bytes(), &got))
	require.Equal(t, 966, got.Regions["SA"])
	require.Equal(t, "US", got.Shared["1"][0])
	for region := range got.Regions {
		require.Equal(t, http.StatusOK, fetchAsset(t, s, s.Paths.Flags+strings.ToLower(region)+".png", nil).Code, region)
	}
}
