package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// "/music" (and the composer music button) fetches live PNG badges from a
// public musicdiary profile (GET /u/{user}/badge/{kind}.png) and sends them
// as images into the open chat.

const (
	defaultMusicDiaryURL = "https://scrobble.mooned.de"
	musicDiarySettingKey = "musicdiary"
	maxBadgeBytes        = 16 << 20
	maxCachedBadges      = 6
)

var errMusicDiaryUserRequired = errors.New("enter your musicdiary username or profile URL (e.g. scrobble.mooned.de/u/name)")

type MusicDiaryConfig struct {
	BaseURL string `json:"baseUrl"`
	User    string `json:"user"`
	Kind    string `json:"kind"`    // now-playing, recent, top, stats, pill, collage
	Theme   string `json:"theme"`   // dark, light, transparent
	Accent  string `json:"accent"`  // "", 4fd1b2, 6b9eff, c084fc, f59e0b, ff4f7b, or 6-hex
	Border  bool   `json:"border"`  // show border on card badges
	Width   int    `json:"width"`   // 300..640 (presets: 360, 440, 540, 640)
	Limit   int    `json:"limit"`   // 1..10 (presets: 3, 5, 8, 10)
	TopType string `json:"topType"` // artists, albums, tracks
	Period  string `json:"period"`  // day, week, month, year, 7d, 30d, 90d, 365d, all
	Mode    string `json:"mode"`    // now, scrobbles, top-artist, top-album
	Grid    string `json:"grid"`    // 3x3, 4x4, 5x5, 5x1, 4x2
	Titles  bool   `json:"titles"`  // collage titles & artists
	Plays   bool   `json:"plays"`   // collage play counts
}

func defaultMusicDiaryConfig() MusicDiaryConfig {
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("STANZA_MUSICDIARY_URL")), "/")
	if base == "" {
		base = defaultMusicDiaryURL
	}
	user := strings.TrimPrefix(strings.TrimSpace(os.Getenv("STANZA_MUSICDIARY_USER")), "@")
	return MusicDiaryConfig{
		BaseURL: base,
		User:    user,
		Kind:    "now-playing",
		Theme:   "dark",
		Border:  true,
		Width:   440,
		Limit:   5,
		TopType: "artists",
		Period:  "7d",
		Mode:    "now",
		Grid:    "3x3",
		Titles:  true,
		Plays:   false,
	}
}

func normalizeMusicDiaryConfig(cfg MusicDiaryConfig) MusicDiaryConfig {
	def := defaultMusicDiaryConfig()
	cfg.BaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if cfg.BaseURL == "" {
		cfg.BaseURL = def.BaseURL
	}
	cfg.User = strings.Trim(strings.TrimPrefix(strings.TrimSpace(cfg.User), "@"), "/")

	switch strings.ToLower(strings.TrimSpace(cfg.Kind)) {
	case "now-playing", "recent", "top", "stats", "pill", "collage":
		cfg.Kind = strings.ToLower(strings.TrimSpace(cfg.Kind))
	default:
		cfg.Kind = def.Kind
	}

	switch strings.ToLower(strings.TrimSpace(cfg.Theme)) {
	case "dark", "light", "transparent":
		cfg.Theme = strings.ToLower(strings.TrimSpace(cfg.Theme))
	default:
		cfg.Theme = def.Theme
	}

	cfg.Accent = sanitizeHexAccent(cfg.Accent)

	if cfg.Width == 0 {
		cfg.Width = def.Width
	} else if cfg.Width < 300 {
		cfg.Width = 300
	} else if cfg.Width > 640 {
		cfg.Width = 640
	}

	if cfg.Limit == 0 {
		cfg.Limit = def.Limit
	} else if cfg.Limit < 1 {
		cfg.Limit = 1
	} else if cfg.Limit > 10 {
		cfg.Limit = 10
	}

	switch strings.ToLower(strings.TrimSpace(cfg.TopType)) {
	case "artists", "albums", "tracks":
		cfg.TopType = strings.ToLower(strings.TrimSpace(cfg.TopType))
	default:
		cfg.TopType = def.TopType
	}

	switch strings.ToLower(strings.TrimSpace(cfg.Period)) {
	case "day", "week", "month", "year", "7d", "30d", "90d", "365d", "all":
		cfg.Period = strings.ToLower(strings.TrimSpace(cfg.Period))
	default:
		if cfg.Kind == "stats" {
			cfg.Period = "all"
		} else {
			cfg.Period = def.Period
		}
	}

	switch strings.ToLower(strings.TrimSpace(cfg.Mode)) {
	case "now", "scrobbles", "top-artist", "top-album":
		cfg.Mode = strings.ToLower(strings.TrimSpace(cfg.Mode))
	default:
		cfg.Mode = def.Mode
	}

	cfg.Grid = normalizeGrid(cfg.Grid)
	return cfg
}

func sanitizeHexAccent(s string) string {
	s = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(s), "#"))
	if len(s) != 6 {
		return ""
	}
	for i := 0; i < 6; i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return ""
		}
	}
	return s
}

func normalizeGrid(raw string) string {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if a, b, ok := strings.Cut(raw, "x"); ok {
		c, err1 := strconv.Atoi(a)
		r, err2 := strconv.Atoi(b)
		if err1 == nil && err2 == nil && c >= 1 && c <= 5 && r >= 1 && r <= 5 {
			return fmt.Sprintf("%dx%d", c, r)
		}
	}
	return "3x3"
}

func loadMusicDiaryConfig(ms *MsgStore) MusicDiaryConfig {
	cfg := defaultMusicDiaryConfig()
	if ms != nil {
		if raw := ms.Setting(musicDiarySettingKey); raw != "" {
			_ = json.Unmarshal([]byte(raw), &cfg)
		}
	}
	return normalizeMusicDiaryConfig(cfg)
}

func saveMusicDiaryConfig(ms *MsgStore, cfg MusicDiaryConfig) {
	if ms == nil {
		return
	}
	b, err := json.Marshal(normalizeMusicDiaryConfig(cfg))
	if err == nil {
		ms.SetSetting(musicDiarySettingKey, string(b))
	}
}

// parseMusicDiaryProfile accepts a bare username ("alice", "@alice"), a profile
// URL ("https://scrobble.mooned.de/u/alice", "scrobble.mooned.de/u/alice/badges"),
// or any badge URL copied from the musicdiary /badges page.
func parseMusicDiaryProfile(raw, fallbackBase string) (baseURL, user string, err error) {
	fallbackBase = strings.TrimRight(strings.TrimSpace(fallbackBase), "/")
	if fallbackBase == "" {
		fallbackBase = defaultMusicDiaryURL
	}
	s := strings.TrimSpace(raw)
	if s == "" {
		return fallbackBase, "", errMusicDiaryUserRequired
	}

	looksLikeURL := strings.Contains(s, "://") || strings.Contains(s, "/")
	if !looksLikeURL {
		u := strings.TrimPrefix(s, "@")
		if u == "" || u == "." || u == ".." {
			return fallbackBase, "", errMusicDiaryUserRequired
		}
		return fallbackBase, u, nil
	}

	if strings.HasPrefix(s, "/u/") || strings.HasPrefix(s, "u/") {
		s = fallbackBase + "/" + strings.TrimLeft(s, "/")
	}

	candidate := s
	if !strings.Contains(candidate, "://") {
		candidate = "https://" + candidate
	}
	parsed, perr := url.Parse(candidate)
	if perr != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return "", "", errors.New("invalid musicdiary URL or username")
	}

	segs := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	uIdx := -1
	for i, seg := range segs {
		if seg == "u" && i+1 < len(segs) && segs[i+1] != "" {
			uIdx = i
			break
		}
	}
	base := parsed.Scheme + "://" + parsed.Host
	if uIdx > 0 {
		base += "/" + strings.Join(segs[:uIdx], "/")
	}
	if uIdx < 0 {
		return base, "", fmt.Errorf("got server %s — include /u/<username> or enter just your username", base)
	}
	uname := segs[uIdx+1]
	if dec, derr := url.PathUnescape(uname); derr == nil && dec != "" {
		uname = dec
	}
	uname = strings.TrimSpace(uname)
	if uname == "" {
		return base, "", errMusicDiaryUserRequired
	}
	return base, uname, nil
}

// parseMusicDiaryArgs applies optional tokens typed after "/music" (such as
// "recent 8", "top albums 30d", "collage 4x4 all", "stats year", "light") on
// top of the user's saved config.
func parseMusicDiaryArgs(args string, cfg MusicDiaryConfig) MusicDiaryConfig {
	cfg = normalizeMusicDiaryConfig(cfg)
	kindChanged := false
	periodSet := false
	for _, tok := range strings.Fields(args) {
		low := strings.ToLower(tok)
		switch low {
		case "np", "now", "now-playing", "nowplaying":
			cfg.Kind = "now-playing"
			kindChanged = true
		case "recent", "listens", "history":
			cfg.Kind = "recent"
			kindChanged = true
		case "top", "charts", "chart":
			cfg.Kind = "top"
			kindChanged = true
		case "artists", "artist":
			cfg.Kind = "top"
			cfg.TopType = "artists"
			kindChanged = true
		case "albums", "album":
			cfg.Kind = "top"
			cfg.TopType = "albums"
			kindChanged = true
		case "tracks", "track", "songs":
			cfg.Kind = "top"
			cfg.TopType = "tracks"
			kindChanged = true
		case "stats", "stat", "overview":
			cfg.Kind = "stats"
			kindChanged = true
		case "pill", "badge":
			cfg.Kind = "pill"
			kindChanged = true
		case "collage", "grid":
			cfg.Kind = "collage"
			kindChanged = true
		case "scrobbles":
			cfg.Kind = "pill"
			cfg.Mode = "scrobbles"
			kindChanged = true
		case "top-artist":
			cfg.Kind = "pill"
			cfg.Mode = "top-artist"
			kindChanged = true
		case "top-album":
			cfg.Kind = "pill"
			cfg.Mode = "top-album"
			kindChanged = true
		case "dark", "light", "transparent":
			cfg.Theme = low
		case "day", "week", "month", "year", "7d", "30d", "90d", "365d", "all":
			cfg.Period = low
			periodSet = true
		case "notitles":
			cfg.Titles = false
		case "titles":
			cfg.Titles = true
		case "plays":
			cfg.Plays = true
		case "noplays":
			cfg.Plays = false
		case "noborder":
			cfg.Border = false
		case "border":
			cfg.Border = true
		default:
			if n, err := strconv.Atoi(low); err == nil {
				if n >= 1 && n <= 10 {
					cfg.Limit = n
				} else if n >= 300 && n <= 640 {
					cfg.Width = n
				}
			} else if g := normalizeGrid(low); g == low {
				cfg.Grid = g
				if !kindChanged {
					cfg.Kind = "collage"
					kindChanged = true
				}
			}
		}
	}
	if kindChanged && cfg.Kind == "stats" && !periodSet {
		cfg.Period = "all"
	}
	return normalizeMusicDiaryConfig(cfg)
}

// musicDiaryBadgeURL constructs the public PNG badge URL matching
// musicdiary/internal/server/badges.go.
func musicDiaryBadgeURL(cfg MusicDiaryConfig) (string, error) {
	cfg = normalizeMusicDiaryConfig(cfg)
	if cfg.User == "" {
		return "", errMusicDiaryUserRequired
	}
	u, err := url.Parse(cfg.BaseURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("invalid musicdiary server URL")
	}

	q := url.Values{}
	if cfg.Kind != "collage" {
		if cfg.Theme != "" && cfg.Theme != "dark" {
			q.Set("theme", cfg.Theme)
		}
		if cfg.Accent != "" {
			q.Set("accent", cfg.Accent)
		}
		if !cfg.Border && cfg.Kind != "pill" {
			q.Set("border", "0")
		}
		if cfg.Kind != "pill" && cfg.Width != 440 {
			q.Set("width", strconv.Itoa(cfg.Width))
		}
	}
	switch cfg.Kind {
	case "recent":
		if cfg.Limit != 5 {
			q.Set("limit", strconv.Itoa(cfg.Limit))
		}
	case "top":
		if cfg.TopType != "artists" {
			q.Set("type", cfg.TopType)
		}
		if cfg.Period != "7d" {
			q.Set("period", cfg.Period)
		}
		if cfg.Limit != 5 {
			q.Set("limit", strconv.Itoa(cfg.Limit))
		}
	case "stats":
		if cfg.Period != "all" {
			q.Set("period", cfg.Period)
		}
	case "pill":
		if cfg.Mode != "now" {
			q.Set("mode", cfg.Mode)
			defP := "7d"
			if cfg.Mode == "scrobbles" {
				defP = "all"
			}
			if cfg.Period != defP {
				q.Set("period", cfg.Period)
			}
		}
	case "collage":
		if cfg.Grid != "3x3" {
			q.Set("grid", cfg.Grid)
		}
		if cfg.Period != "7d" {
			q.Set("period", cfg.Period)
		}
		if !cfg.Titles {
			q.Set("titles", "0")
		}
		if cfg.Plays {
			q.Set("plays", "1")
		}
	}

	path := strings.TrimRight(cfg.BaseURL, "/") + "/u/" + url.PathEscape(cfg.User) + "/badge/" + cfg.Kind + ".png"
	if enc := q.Encode(); enc != "" {
		path += "?" + enc
	}
	return path, nil
}

var musicDiaryClient = &http.Client{Timeout: 15 * time.Second}

func fetchMusicDiaryBadge(ctx context.Context, badgeURL, outDir string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", badgeURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "Stanza")
	req.Header.Set("Accept", "image/png, image/jpeg")

	res, err := musicDiaryClient.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()

	if res.StatusCode == http.StatusNotFound {
		return "", errors.New("profile or badge not found (404) — check username and make sure your profile is public in musicdiary Settings")
	}
	if res.StatusCode/100 != 2 {
		return "", fmt.Errorf("musicdiary returned HTTP %d", res.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(res.Body, maxBadgeBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxBadgeBytes {
		return "", errors.New("badge image too large")
	}

	ext := ""
	switch {
	case bytes.HasPrefix(data, []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}):
		ext = ".png"
	case bytes.HasPrefix(data, []byte{0xff, 0xd8, 0xff}):
		ext = ".jpg"
	default:
		ct := res.Header.Get("Content-Type")
		return "", fmt.Errorf("unexpected response from musicdiary (not a PNG/JPEG image; Content-Type: %s)", ct)
	}

	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", err
	}
	out := filepath.Join(outDir, fmt.Sprintf("badge-%d%s", time.Now().UnixNano(), ext))
	if err := os.WriteFile(out, data, 0o600); err != nil {
		return "", err
	}
	pruneMusicDiaryCache(outDir, maxCachedBadges)
	return out, nil
}

func pruneMusicDiaryCache(dir string, keep int) {
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) <= keep {
		return
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasPrefix(e.Name(), "badge-") {
			names = append(names, e.Name())
		}
	}
	if len(names) <= keep {
		return
	}
	sort.Strings(names)
	for _, name := range names[:len(names)-keep] {
		_ = os.Remove(filepath.Join(dir, name))
	}
}
