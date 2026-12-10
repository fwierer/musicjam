package main

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"
)

var videoIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{11}$`)

type Song struct {
	ID      string `json:"id,omitempty"`
	VideoID string `json:"videoId"`
	Title   string `json:"title"`
	Channel string `json:"channel"`
}

type SearchResult struct {
	VideoID   string `json:"videoId"`
	Title     string `json:"title"`
	Channel   string `json:"channel"`
	Thumbnail string `json:"thumbnail"`
}

type catalogVideo struct {
	VideoID       string
	Title         string
	Channel       string
	Tags          []string
	Embeddable    bool
	PrivacyStatus string
	UploadStatus  string
	YtRating      string
	Searchable    bool
}

func (v catalogVideo) thumbnail() string {
	return "https://i.ytimg.com/vi/" + v.VideoID + "/default.jpg"
}

func (v catalogVideo) isPlayable() bool {
	if !v.Embeddable || v.Title == "" {
		return false
	}
	if v.PrivacyStatus != "" && v.PrivacyStatus != "public" && v.PrivacyStatus != "unlisted" {
		return false
	}
	if strings.EqualFold(v.YtRating, "ytAgeRestricted") {
		return false
	}
	switch strings.ToLower(v.UploadStatus) {
	case "rejected", "failed", "deleted":
		return false
	}
	return true
}

func defaultCatalog() []catalogVideo {
	return []catalogVideo{
		{
			VideoID:       "fJ9rUzIMcZQ",
			Title:         "Queen - Bohemian Rhapsody",
			Channel:       "Queen Official",
			Tags:          []string{"rock", "classic rock", "pop", "queen", "bohemian", "rhapsody"},
			Embeddable:    true,
			PrivacyStatus: "public",
			UploadStatus:  "processed",
			Searchable:    true,
		},
		{
			VideoID:       "tAGnKpE4NCI",
			Title:         "Metallica - Nothing Else Matters",
			Channel:       "Metallica",
			Tags:          []string{"metal", "rock", "heavy metal", "metallica", "guitar"},
			Embeddable:    true,
			PrivacyStatus: "public",
			UploadStatus:  "processed",
			Searchable:    true,
		},
		{
			VideoID:       "4Tr0otuiQuU",
			Title:         "Beethoven - Moonlight Sonata",
			Channel:       "Classical Tunes",
			Tags:          []string{"classical", "piano", "beethoven", "sonata", "instrumental"},
			Embeddable:    true,
			PrivacyStatus: "public",
			UploadStatus:  "processed",
			Searchable:    true,
		},
		{
			VideoID:       "FGBhQbmPwH8",
			Title:         "Daft Punk - One More Time",
			Channel:       "Daft Punk",
			Tags:          []string{"electronic", "dance", "house", "pop", "daft punk"},
			Embeddable:    true,
			PrivacyStatus: "public",
			UploadStatus:  "processed",
			Searchable:    true,
		},
		{
			VideoID:       "zqNTltOGh5c",
			Title:         "Miles Davis - So What",
			Channel:       "Miles Davis",
			Tags:          []string{"jazz", "blues", "r&b", "trumpet", "miles davis"},
			Embeddable:    true,
			PrivacyStatus: "public",
			UploadStatus:  "processed",
			Searchable:    true,
		},
		{
			VideoID:       "K4DyBUG242c",
			Title:         "Cartoon - On & On (feat. Daniel Levi)",
			Channel:       "NoCopyrightSounds",
			Tags:          []string{"pop", "electronic", "ncs", "reggae", "cartoon", "daniel levi"},
			Embeddable:    true,
			PrivacyStatus: "public",
			UploadStatus:  "processed",
			Searchable:    true,
		},
		{
			VideoID:       "bM7SZ5SBzyY",
			Title:         "Alan Walker - Fade",
			Channel:       "NoCopyrightSounds",
			Tags:          []string{"electronic", "edm", "ncs", "alan walker", "fade"},
			Embeddable:    true,
			PrivacyStatus: "public",
			UploadStatus:  "processed",
			Searchable:    true,
		},
		{
			VideoID:       "5qap5aO4i9A",
			Title:         "lofi hip hop beats to relax/study to",
			Channel:       "Lofi Girl",
			Tags:          []string{"hip-hop", "hip hop", "lofi", "chill", "r&b", "country", "beats"},
			Embeddable:    true,
			PrivacyStatus: "public",
			UploadStatus:  "processed",
			Searchable:    true,
		},
		{
			// Unsearchable negative-test fixture for verifying age-restriction rejection on lookup.
			VideoID:       "ageRestrVid",
			Title:         "Age Restricted Test Video",
			Channel:       "Restricted Test Channel",
			Embeddable:    true,
			PrivacyStatus: "public",
			UploadStatus:  "processed",
			YtRating:      "ytAgeRestricted",
			Searchable:    false,
		},
	}
}

type fakeYouTubeServer struct {
	catalog     []catalogVideo
	byID        map[string]catalogVideo
	fallbackAll bool
}

func newFakeYouTubeServer() *fakeYouTubeServer {
	catalog := defaultCatalog()
	byID := make(map[string]catalogVideo, len(catalog))
	for _, v := range catalog {
		byID[v.VideoID] = v
	}
	fallback := strings.EqualFold(strings.TrimSpace(os.Getenv("FAKE_YT_FALLBACK_ALL")), "true")
	return &fakeYouTubeServer{
		catalog:     catalog,
		byID:        byID,
		fallbackAll: fallback,
	}
}

func tokenize(input string) []string {
	return strings.FieldsFunc(strings.ToLower(input), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r) && r != '&'
	})
}

func isWildcardQuery(q string) bool {
	switch strings.ToLower(strings.TrimSpace(q)) {
	case "*", "all", "any", "music", "song", "songs", "test", "video", "videos":
		return true
	default:
		return false
	}
}

func wordSliceMatchesToken(words []string, tok string) bool {
	for _, w := range words {
		if w == tok || (len(tok) >= 3 && strings.HasPrefix(w, tok)) {
			return true
		}
	}
	return false
}

func (s *fakeYouTubeServer) searchCatalog(query string, limit int) []catalogVideo {
	if limit <= 0 {
		limit = 5
	}
	playable := make([]catalogVideo, 0, len(s.catalog))
	for _, v := range s.catalog {
		if v.Searchable && v.isPlayable() {
			playable = append(playable, v)
		}
	}

	if isWildcardQuery(query) {
		if len(playable) > limit {
			return playable[:limit]
		}
		return playable
	}

	trimmed := strings.TrimSpace(query)
	lowerQuery := strings.ToLower(trimmed)
	tokens := tokenize(trimmed)

	type scored struct {
		video catalogVideo
		score int
	}
	matches := make([]scored, 0, len(playable))

	for _, v := range playable {
		score := 0
		if strings.EqualFold(v.VideoID, trimmed) {
			score += 100
		}
		lowerTitle := strings.ToLower(v.Title)
		lowerChannel := strings.ToLower(v.Channel)
		joinedTags := strings.ToLower(strings.Join(v.Tags, " "))

		if len(lowerQuery) >= 3 {
			if strings.Contains(lowerTitle, lowerQuery) {
				score += 10
			}
			if strings.Contains(lowerChannel, lowerQuery) {
				score += 8
			}
			if strings.Contains(joinedTags, lowerQuery) {
				score += 6
			}
		}

		titleWords := tokenize(v.Title)
		channelWords := tokenize(v.Channel)
		tagWords := tokenize(joinedTags)

		for _, tok := range tokens {
			if wordSliceMatchesToken(titleWords, tok) {
				score += 4
			}
			if wordSliceMatchesToken(channelWords, tok) {
				score += 3
			}
			if wordSliceMatchesToken(tagWords, tok) {
				score += 2
			}
		}

		if score > 0 {
			matches = append(matches, scored{video: v, score: score})
		}
	}

	if len(matches) == 0 && s.fallbackAll {
		if len(playable) > limit {
			return playable[:limit]
		}
		return playable
	}

	sort.SliceStable(matches, func(i, j int) bool {
		return matches[i].score > matches[j].score
	})

	if len(matches) > limit {
		matches = matches[:limit]
	}
	results := make([]catalogVideo, 0, len(matches))
	for _, m := range matches {
		results = append(results, m.video)
	}
	return results
}

// --- Google YouTube Data API v3 Mock Endpoints ---

type ytThumbnail struct {
	URL string `json:"url"`
}

type ytThumbnails struct {
	Default ytThumbnail `json:"default"`
}

type ytSnippet struct {
	Title        string       `json:"title"`
	ChannelTitle string       `json:"channelTitle"`
	Thumbnails   ytThumbnails `json:"thumbnails"`
}

type ytSearchID struct {
	Kind    string `json:"kind"`
	VideoID string `json:"videoId"`
}

type ytSearchItem struct {
	Kind    string     `json:"kind"`
	ID      ytSearchID `json:"id"`
	Snippet ytSnippet  `json:"snippet"`
}

type ytPageInfo struct {
	TotalResults   int `json:"totalResults"`
	ResultsPerPage int `json:"resultsPerPage"`
}

type ytSearchListResponse struct {
	Kind     string         `json:"kind"`
	PageInfo ytPageInfo     `json:"pageInfo"`
	Items    []ytSearchItem `json:"items"`
}

type ytVideoStatus struct {
	UploadStatus  string `json:"uploadStatus"`
	PrivacyStatus string `json:"privacyStatus"`
	Embeddable    bool   `json:"embeddable"`
}

type ytContentRating struct {
	YtRating string `json:"ytRating,omitempty"`
}

type ytContentDetails struct {
	ContentRating ytContentRating `json:"contentRating"`
}

type ytVideoItem struct {
	Kind           string           `json:"kind"`
	ID             string           `json:"id"`
	Snippet        ytSnippet        `json:"snippet"`
	Status         ytVideoStatus    `json:"status"`
	ContentDetails ytContentDetails `json:"contentDetails"`
}

type ytVideoListResponse struct {
	Kind  string        `json:"kind"`
	Items []ytVideoItem `json:"items"`
}

func (s *fakeYouTubeServer) handleYouTubeV3Search(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if query == "" {
		http.Error(w, "missing query", http.StatusBadRequest)
		return
	}

	maxResults := 5
	if rawMax := strings.TrimSpace(r.URL.Query().Get("maxResults")); rawMax != "" {
		if parsed, err := strconv.Atoi(rawMax); err == nil && parsed > 0 {
			if parsed > 50 {
				parsed = 50
			}
			maxResults = parsed
		}
	}

	matched := s.searchCatalog(query, maxResults)
	items := make([]ytSearchItem, 0, len(matched))
	for _, v := range matched {
		items = append(items, ytSearchItem{
			Kind: "youtube#searchResult",
			ID: ytSearchID{
				Kind:    "youtube#video",
				VideoID: v.VideoID,
			},
			Snippet: ytSnippet{
				Title:        v.Title,
				ChannelTitle: v.Channel,
				Thumbnails: ytThumbnails{
					Default: ytThumbnail{URL: v.thumbnail()},
				},
			},
		})
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(ytSearchListResponse{
		Kind: "youtube#searchListResponse",
		PageInfo: ytPageInfo{
			TotalResults:   len(items),
			ResultsPerPage: maxResults,
		},
		Items: items,
	})
}

func (s *fakeYouTubeServer) handleYouTubeV3Videos(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	rawIDs := strings.TrimSpace(r.URL.Query().Get("id"))
	if rawIDs == "" {
		http.Error(w, "missing id parameter", http.StatusBadRequest)
		return
	}

	parts := strings.Split(rawIDs, ",")
	items := make([]ytVideoItem, 0, len(parts))
	seen := make(map[string]bool, len(parts))
	for _, raw := range parts {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		v, ok := s.byID[id]
		if !ok {
			continue
		}
		items = append(items, ytVideoItem{
			Kind: "youtube#video",
			ID:   v.VideoID,
			Snippet: ytSnippet{
				Title:        v.Title,
				ChannelTitle: v.Channel,
				Thumbnails: ytThumbnails{
					Default: ytThumbnail{URL: v.thumbnail()},
				},
			},
			Status: ytVideoStatus{
				UploadStatus:  v.UploadStatus,
				PrivacyStatus: v.PrivacyStatus,
				Embeddable:    v.Embeddable,
			},
			ContentDetails: ytContentDetails{
				ContentRating: ytContentRating{YtRating: v.YtRating},
			},
		})
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(ytVideoListResponse{
		Kind:  "youtube#videoListResponse",
		Items: items,
	})
}

// --- Direct MusicJam Search Catalog Compatibility Endpoints ---

func (s *fakeYouTubeServer) handleDirectSearch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if query == "" {
		http.Error(w, "missing query", http.StatusBadRequest)
		return
	}

	matched := s.searchCatalog(query, 5)
	results := make([]SearchResult, 0, len(matched))
	for _, v := range matched {
		results = append(results, SearchResult{
			VideoID:   v.VideoID,
			Title:     v.Title,
			Channel:   v.Channel,
			Thumbnail: v.thumbnail(),
		})
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(results)
}

func (s *fakeYouTubeServer) handleDirectLookup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	videoID := strings.TrimSpace(r.URL.Query().Get("id"))
	if !videoIDPattern.MatchString(videoID) {
		http.Error(w, "invalid video ID", http.StatusBadRequest)
		return
	}
	v, ok := s.byID[videoID]
	if !ok || !v.isPlayable() {
		http.Error(w, "video could not be verified for embedding", http.StatusBadGateway)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(Song{
		VideoID: v.VideoID,
		Title:   v.Title,
		Channel: v.Channel,
	})
}

func (s *fakeYouTubeServer) handleCatalog(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	results := make([]SearchResult, 0, len(s.catalog))
	for _, v := range s.catalog {
		if !v.Searchable || !v.isPlayable() {
			continue
		}
		results = append(results, SearchResult{
			VideoID:   v.VideoID,
			Title:     v.Title,
			Channel:   v.Channel,
			Thumbnail: v.thumbnail(),
		})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(results)
}

func handleHealthz(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", "GET")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`{"status":"ok"}`))
}

func registerRoutes(mux *http.ServeMux, srv *fakeYouTubeServer) {
	mux.HandleFunc("/youtube/v3/search", srv.handleYouTubeV3Search)
	mux.HandleFunc("/youtube/v3/videos", srv.handleYouTubeV3Videos)
	mux.HandleFunc("/search", srv.handleDirectSearch)
	mux.HandleFunc("/lookup", srv.handleDirectLookup)
	mux.HandleFunc("/catalog", srv.handleCatalog)
	mux.HandleFunc("/healthz", handleHealthz)
}

func main() {
	port := strings.TrimSpace(os.Getenv("PORT"))
	if port == "" {
		port = "8085"
	}

	srv := newFakeYouTubeServer()
	mux := http.NewServeMux()
	registerRoutes(mux, srv)

	server := &http.Server{
		Addr:              ":" + port,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
	}
	log.Printf("Fake YouTube Test API listening on :%s", port)
	log.Fatal(server.ListenAndServe())
}
