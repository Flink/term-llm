package uiasset

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"sync"

	"github.com/term-llm/term-llm/internal/app/serve/wire"
	"github.com/term-llm/term-llm/internal/serveui"
)

// Entry holds the precomputed ETag and gzip-compressed form of an
// embedded UI asset. Both are derived from the raw content and never change
// for the lifetime of the process, so computing them once and caching avoids
// per-request sha256 + gzip work.
// Callers must treat entries and their compressed bytes as immutable.
type Entry struct {
	ETag       string
	Compressed []byte // gzip-compressed; nil when content type is not compressible
}

// cache maps [16]byte (leading bytes of sha256(raw content)) to
// *Entry. Using an array key keeps comparisons cheap and
// allocation-free.
var cache sync.Map

// GetOrBuildEntry returns the cached entry for data, building and storing it
// on the first call for each unique content.
func GetOrBuildEntry(data []byte, compressible bool) *Entry {
	sum := sha256.Sum256(data)
	var key [16]byte
	copy(key[:], sum[:16])
	if v, ok := cache.Load(key); ok {
		return v.(*Entry)
	}
	e := &Entry{
		ETag: `"` + hex.EncodeToString(sum[:]) + `"`,
	}
	if compressible {
		var buf bytes.Buffer
		gz := gzip.NewWriter(&buf)
		_, _ = gz.Write(data)
		_ = gz.Close()
		e.Compressed = buf.Bytes()
	}
	actual, _ := cache.LoadOrStore(key, e)
	return actual.(*Entry)
}

// ServeBytes serves raw UI content with cached gzip and optional conditional caching.
func ServeBytes(w http.ResponseWriter, r *http.Request, data []byte, contentType, cacheControl string, conditional bool) {
	entry := GetOrBuildEntry(data, wire.CompressibleContentType(contentType))
	writeEntry(w, r, entry, func() ([]byte, error) { return data, nil }, contentType, cacheControl, conditional)
}

// PrecompressedAssets maps embedded asset names that the build stored
// gzip-compressed to entries whose compressed bytes are the stored bytes.
// serveui.EncodedAsset accepts only canonical names and entries are stored
// only after it succeeds, so the map is bounded by the embedded asset set.
// Callers may inspect this cache but must not mutate it or its entries.
var PrecompressedAssets sync.Map

// EmbeddedAssetEntry returns the cache entry for a named embedded asset.
// Precompressed assets are cached by name and need no runtime compression;
// raw assets also return their content for an identity response.
func EmbeddedAssetEntry(name string, compressible bool) (*Entry, []byte, error) {
	if v, ok := PrecompressedAssets.Load(name); ok {
		return v.(*Entry), nil, nil
	}
	data, gzipped, err := serveui.EncodedAsset(name)
	if err != nil {
		return nil, nil, err
	}
	if !gzipped {
		return GetOrBuildEntry(data, compressible), data, nil
	}
	sum := sha256.Sum256(data)
	entry := &Entry{ETag: `"` + hex.EncodeToString(sum[:]) + `"`, Compressed: data}
	actual, _ := PrecompressedAssets.LoadOrStore(name, entry)
	return actual.(*Entry), nil, nil
}

// ServeEmbeddedAsset serves a named embedded asset with conditional caching.
// It reports false when the asset does not exist. contentType is detected from
// the content when empty.
func ServeEmbeddedAsset(w http.ResponseWriter, r *http.Request, name, contentType, cacheControl string) bool {
	identity := func() ([]byte, error) { return serveui.StaticAsset(name) }
	if contentType == "" {
		raw, err := identity()
		if err != nil {
			return false
		}
		contentType = http.DetectContentType(raw)
	}
	entry, raw, err := EmbeddedAssetEntry(name, wire.CompressibleContentType(contentType))
	if err != nil {
		return false
	}
	if raw != nil {
		identity = func() ([]byte, error) { return raw, nil }
	}
	writeEntry(w, r, entry, identity, contentType, cacheControl, true)
	return true
}

// writeEntry writes a cached asset, preferring its gzip bytes. The
// identity body is only produced for clients that do not accept gzip.
func writeEntry(w http.ResponseWriter, r *http.Request, entry *Entry, identity func() ([]byte, error), contentType, cacheControl string, conditional bool) {
	header := w.Header()
	if contentType != "" {
		header.Set("Content-Type", contentType)
	}
	if cacheControl != "" {
		header.Set("Cache-Control", cacheControl)
	}
	if entry.Compressed != nil {
		wire.AddVary(header, "Accept-Encoding")
	}

	if conditional {
		header.Set("ETag", entry.ETag)
		if wire.ETagMatches(r.Header.Get("If-None-Match"), entry.ETag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}

	var body []byte
	if entry.Compressed != nil && wire.AcceptsGzip(r.Header.Get("Accept-Encoding")) {
		body = entry.Compressed
		header.Set("Content-Encoding", "gzip")
	} else {
		raw, err := identity()
		if err != nil {
			http.Error(w, "asset unavailable", http.StatusInternalServerError)
			return
		}
		body = raw
	}
	header.Set("Content-Length", strconv.Itoa(len(body)))

	if r.Method == http.MethodHead {
		w.WriteHeader(http.StatusOK)
		return
	}
	_, _ = w.Write(body)
}
