package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func newTestMux() *http.ServeMux {
	srv := newFakeYouTubeServer()
	mux := http.NewServeMux()
	registerRoutes(mux, srv)
	return mux
}

func TestYouTubeV3SearchAndVideosEndpoints(t *testing.T) {
	mux := newTestMux()

	// 1. Specific artist/genre query ranks matching video first
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/youtube/v3/search?part=snippet&type=video&q=queen+rock", nil))
	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}

	var searchResp ytSearchListResponse
	if err := json.NewDecoder(w.Body).Decode(&searchResp); err != nil {
		t.Fatal(err)
	}
	if len(searchResp.Items) == 0 {
		t.Fatal("expected matching items for 'queen rock'")
	}
	if searchResp.Items[0].ID.VideoID != "fJ9rUzIMcZQ" {
		t.Fatalf("expected Queen Bohemian Rhapsody first, got %+v", searchResp.Items[0])
	}

	// 2. Wildcard query defaults to 5 playable results
	wAll := httptest.NewRecorder()
	mux.ServeHTTP(wAll, httptest.NewRequest(http.MethodGet, "/youtube/v3/search?q=all", nil))
	if wAll.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", wAll.Code)
	}
	var allResp ytSearchListResponse
	if err := json.NewDecoder(wAll.Body).Decode(&allResp); err != nil {
		t.Fatal(err)
	}
	if len(allResp.Items) != 5 {
		t.Fatalf("expected default 5 items, got %d", len(allResp.Items))
	}

	// 3. Unknown search query returns empty items array (not error)
	wEmpty := httptest.NewRecorder()
	mux.ServeHTTP(wEmpty, httptest.NewRequest(http.MethodGet, "/youtube/v3/search?q=zzzz_no_such_video_999", nil))
	if wEmpty.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", wEmpty.Code)
	}
	var emptyResp ytSearchListResponse
	if err := json.NewDecoder(wEmpty.Body).Decode(&emptyResp); err != nil {
		t.Fatal(err)
	}
	if len(emptyResp.Items) != 0 {
		t.Fatalf("expected 0 items, got %d", len(emptyResp.Items))
	}

	// 4. videos.list returns embeddable metadata for known IDs and omits unknown IDs
	wVids := httptest.NewRecorder()
	mux.ServeHTTP(wVids, httptest.NewRequest(http.MethodGet, "/youtube/v3/videos?part=snippet,status,contentDetails&id=fJ9rUzIMcZQ,FGBhQbmPwH8,unknown1234", nil))
	if wVids.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", wVids.Code)
	}
	var vidsResp ytVideoListResponse
	if err := json.NewDecoder(wVids.Body).Decode(&vidsResp); err != nil {
		t.Fatal(err)
	}
	if len(vidsResp.Items) != 2 {
		t.Fatalf("expected 2 known videos, got %d", len(vidsResp.Items))
	}
	for _, item := range vidsResp.Items {
		if !item.Status.Embeddable || item.Status.PrivacyStatus != "public" {
			t.Fatalf("expected public embeddable video, got %+v", item)
		}
	}

	// 5. Negative-test age-restricted fixture is available via videos.list but never via search
	wRestricted := httptest.NewRecorder()
	mux.ServeHTTP(wRestricted, httptest.NewRequest(http.MethodGet, "/youtube/v3/videos?id=ageRestrVid", nil))
	var restrResp ytVideoListResponse
	if err := json.NewDecoder(wRestricted.Body).Decode(&restrResp); err != nil {
		t.Fatal(err)
	}
	if len(restrResp.Items) != 1 || restrResp.Items[0].ContentDetails.ContentRating.YtRating != "ytAgeRestricted" {
		t.Fatalf("expected ageRestrVid with ytAgeRestricted rating, got %+v", restrResp.Items)
	}
}

func TestDirectMusicJamSearchAndLookupStrictJSON(t *testing.T) {
	mux := newTestMux()

	// Strict decoding (DisallowUnknownFields) matches backend/clients.go
	wSearch := httptest.NewRecorder()
	mux.ServeHTTP(wSearch, httptest.NewRequest(http.MethodGet, "/search?q=daft+punk", nil))
	if wSearch.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", wSearch.Code)
	}
	var results []SearchResult
	decSearch := json.NewDecoder(wSearch.Body)
	decSearch.DisallowUnknownFields()
	if err := decSearch.Decode(&results); err != nil {
		t.Fatalf("strict search decode failed: %v", err)
	}
	if err := decSearch.Decode(new(any)); err != io.EOF {
		t.Fatalf("unexpected trailing output: %v", err)
	}
	if len(results) == 0 || results[0].VideoID != "FGBhQbmPwH8" {
		t.Fatalf("expected Daft Punk video first, got %+v", results)
	}

	// Strict decoding (DisallowUnknownFields) matches backend/LLM/main.go
	locustCatalogIDs := []string{
		"fJ9rUzIMcZQ",
		"tAGnKpE4NCI",
		"4Tr0otuiQuU",
		"FGBhQbmPwH8",
		"zqNTltOGh5c",
		"K4DyBUG242c",
		"bM7SZ5SBzyY",
		"5qap5aO4i9A",
	}
	for _, id := range locustCatalogIDs {
		wLookup := httptest.NewRecorder()
		mux.ServeHTTP(wLookup, httptest.NewRequest(http.MethodGet, "/lookup?id="+id, nil))
		if wLookup.Code != http.StatusOK {
			t.Fatalf("lookup for %s returned %d: %s", id, wLookup.Code, wLookup.Body.String())
		}
		var song Song
		decLookup := json.NewDecoder(wLookup.Body)
		decLookup.DisallowUnknownFields()
		if err := decLookup.Decode(&song); err != nil {
			t.Fatalf("strict lookup decode failed for %s: %v", id, err)
		}
		if song.VideoID != id || song.Title == "" || song.Channel == "" {
			t.Fatalf("unexpected song payload for %s: %+v", id, song)
		}
	}

	// Age-restricted and unknown video IDs fail verification on /lookup
	for _, badID := range []string{"ageRestrVid", "unknown1234"} {
		wBad := httptest.NewRecorder()
		mux.ServeHTTP(wBad, httptest.NewRequest(http.MethodGet, "/lookup?id="+badID, nil))
		if wBad.Code != http.StatusBadGateway {
			t.Fatalf("expected 502 for %s, got %d", badID, wBad.Code)
		}
	}
}

func TestValidationMethodsCatalogAndHealthz(t *testing.T) {
	mux := newTestMux()

	wHealth := httptest.NewRecorder()
	mux.ServeHTTP(wHealth, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if wHealth.Code != http.StatusOK {
		t.Fatalf("expected 200 on /healthz, got %d", wHealth.Code)
	}

	wCatalog := httptest.NewRecorder()
	mux.ServeHTTP(wCatalog, httptest.NewRequest(http.MethodGet, "/catalog", nil))
	if wCatalog.Code != http.StatusOK {
		t.Fatalf("expected 200 on /catalog, got %d", wCatalog.Code)
	}
	var catalog []SearchResult
	if err := json.NewDecoder(wCatalog.Body).Decode(&catalog); err != nil {
		t.Fatal(err)
	}
	if len(catalog) != 8 {
		t.Fatalf("expected 8 playable catalog tracks, got %d", len(catalog))
	}

	cases := []struct {
		method string
		target string
		want   int
	}{
		{http.MethodPost, "/youtube/v3/search?q=rock", http.StatusMethodNotAllowed},
		{http.MethodPost, "/youtube/v3/videos?id=fJ9rUzIMcZQ", http.StatusMethodNotAllowed},
		{http.MethodPost, "/search?q=rock", http.StatusMethodNotAllowed},
		{http.MethodPost, "/lookup?id=fJ9rUzIMcZQ", http.StatusMethodNotAllowed},
		{http.MethodPost, "/healthz", http.StatusMethodNotAllowed},
		{http.MethodGet, "/youtube/v3/search", http.StatusBadRequest},
		{http.MethodGet, "/youtube/v3/videos", http.StatusBadRequest},
		{http.MethodGet, "/search", http.StatusBadRequest},
		{http.MethodGet, "/lookup?id=short", http.StatusBadRequest},
	}
	for _, tc := range cases {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(tc.method, tc.target, nil))
		if w.Code != tc.want {
			t.Fatalf("%s %s: expected %d, got %d", tc.method, tc.target, tc.want, w.Code)
		}
	}
}
