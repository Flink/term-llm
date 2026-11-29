package uiasset

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func TestServeBytesSharesCacheAcrossConcurrentRequests(t *testing.T) {
	data := []byte(strings.Repeat("shared asset representation\n", 64))
	const requests = 16
	entries := make(chan *Entry, requests)
	errors := make(chan error, requests)
	var wg sync.WaitGroup
	for i := range requests {
		wg.Add(1)
		go func() {
			defer wg.Done()
			method := http.MethodGet
			if i%2 == 0 {
				method = http.MethodHead
			}
			req := httptest.NewRequest(method, "/asset", nil)
			req.Header.Set("Accept-Encoding", "gzip")
			rr := httptest.NewRecorder()
			ServeBytes(rr, req, data, "text/javascript", "no-cache", true)
			entry := GetOrBuildEntry(data, true)
			entries <- entry
			if rr.Code != http.StatusOK || rr.Header().Get("ETag") != entry.ETag ||
				rr.Header().Get("Content-Encoding") != "gzip" ||
				rr.Header().Get("Content-Length") != strconv.Itoa(len(entry.Compressed)) ||
				rr.Header().Get("Vary") != "Accept-Encoding" ||
				rr.Header().Get("Cache-Control") != "no-cache" {
				errors <- fmt.Errorf("%s: status=%d headers=%v", method, rr.Code, rr.Header())
				return
			}
			if method == http.MethodHead {
				if rr.Body.Len() != 0 {
					errors <- fmt.Errorf("HEAD returned %d body bytes", rr.Body.Len())
				}
				return
			}
			zr, err := gzip.NewReader(rr.Body)
			if err != nil {
				errors <- err
				return
			}
			body, err := io.ReadAll(zr)
			_ = zr.Close()
			if err != nil || !bytes.Equal(body, data) {
				errors <- fmt.Errorf("gzip body differs: %v", err)
			}
		}()
	}
	wg.Wait()
	close(entries)
	close(errors)
	for err := range errors {
		t.Error(err)
	}
	entry := GetOrBuildEntry(data, true)
	for got := range entries {
		if got != entry {
			t.Fatal("concurrent requests did not share the cached entry")
		}
	}
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		req := httptest.NewRequest(method, "/asset", nil)
		req.Header.Set("If-None-Match", entry.ETag)
		rr := httptest.NewRecorder()
		ServeBytes(rr, req, data, "text/javascript", "no-cache", true)
		if rr.Code != http.StatusNotModified || rr.Body.Len() != 0 || rr.Header().Get("Vary") != "Accept-Encoding" {
			t.Fatalf("conditional %s: status=%d headers=%v body=%q", method, rr.Code, rr.Header(), rr.Body.String())
		}
	}
}
