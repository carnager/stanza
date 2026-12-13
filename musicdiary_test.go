package main

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseMusicDiaryProfile(t *testing.T) {
	tests := []struct {
		in       string
		fallback string
		wantBase string
		wantUser string
		wantErr  bool
	}{
		{
			in:       "alice",
			fallback: defaultMusicDiaryURL,
			wantBase: "https://scrobble.mooned.de",
			wantUser: "alice",
		},
		{
			in:       "@john.doe",
			fallback: defaultMusicDiaryURL,
			wantBase: "https://scrobble.mooned.de",
			wantUser: "john.doe",
		},
		{
			in:       "https://scrobble.mooned.de/u/alice",
			fallback: defaultMusicDiaryURL,
			wantBase: "https://scrobble.mooned.de",
			wantUser: "alice",
		},
		{
			in:       "https://scrobble.mooned.de/u/alice/badges",
			fallback: defaultMusicDiaryURL,
			wantBase: "https://scrobble.mooned.de",
			wantUser: "alice",
		},
		{
			in:       "https://scrobble.mooned.de/u/alice/badge/now-playing.png?theme=light",
			fallback: defaultMusicDiaryURL,
			wantBase: "https://scrobble.mooned.de",
			wantUser: "alice",
		},
		{
			in:       "music.example.org/diary/u/bob/charts",
			fallback: defaultMusicDiaryURL,
			wantBase: "https://music.example.org/diary",
			wantUser: "bob",
		},
		{
			in:       "/u/charlie",
			fallback: "https://scrobble.mooned.de",
			wantBase: "https://scrobble.mooned.de",
			wantUser: "charlie",
		},
		{
			in:       "https://scrobble.mooned.de/badges",
			fallback: defaultMusicDiaryURL,
			wantBase: "https://scrobble.mooned.de",
			wantErr:  true,
		},
		{
			in:       "",
			fallback: defaultMusicDiaryURL,
			wantBase: "https://scrobble.mooned.de",
			wantErr:  true,
		},
	}

	for _, tc := range tests {
		base, user, err := parseMusicDiaryProfile(tc.in, tc.fallback)
		if (err != nil) != tc.wantErr {
			t.Fatalf("parseMusicDiaryProfile(%q) err=%v, wantErr=%v", tc.in, err, tc.wantErr)
		}
		if base != tc.wantBase || user != tc.wantUser {
			t.Fatalf("parseMusicDiaryProfile(%q) = (%q, %q), want (%q, %q)", tc.in, base, user, tc.wantBase, tc.wantUser)
		}
	}
}

func TestMusicDiaryBadgeURL(t *testing.T) {
	base := MusicDiaryConfig{
		BaseURL: "https://scrobble.mooned.de",
		User:    "alice",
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
	}

	tests := []struct {
		name string
		mod  func(*MusicDiaryConfig)
		want string
	}{
		{
			name: "now-playing default",
			mod:  func(c *MusicDiaryConfig) {},
			want: "https://scrobble.mooned.de/u/alice/badge/now-playing.png",
		},
		{
			name: "now-playing customized",
			mod: func(c *MusicDiaryConfig) {
				c.Theme = "light"
				c.Accent = "#4FD1B2"
				c.Border = false
				c.Width = 540
			},
			want: "https://scrobble.mooned.de/u/alice/badge/now-playing.png?accent=4fd1b2&border=0&theme=light&width=540",
		},
		{
			name: "recent custom limit",
			mod: func(c *MusicDiaryConfig) {
				c.Kind = "recent"
				c.Limit = 8
			},
			want: "https://scrobble.mooned.de/u/alice/badge/recent.png?limit=8",
		},
		{
			name: "top albums 30d",
			mod: func(c *MusicDiaryConfig) {
				c.Kind = "top"
				c.TopType = "albums"
				c.Period = "30d"
				c.Limit = 10
			},
			want: "https://scrobble.mooned.de/u/alice/badge/top.png?limit=10&period=30d&type=albums",
		},
		{
			name: "stats all time default omits period",
			mod: func(c *MusicDiaryConfig) {
				c.Kind = "stats"
				c.Period = "all"
			},
			want: "https://scrobble.mooned.de/u/alice/badge/stats.png",
		},
		{
			name: "stats year",
			mod: func(c *MusicDiaryConfig) {
				c.Kind = "stats"
				c.Period = "year"
			},
			want: "https://scrobble.mooned.de/u/alice/badge/stats.png?period=year",
		},
		{
			name: "pill top-artist 90d omits border and width",
			mod: func(c *MusicDiaryConfig) {
				c.Kind = "pill"
				c.Mode = "top-artist"
				c.Period = "90d"
				c.Border = false
				c.Width = 540
			},
			want: "https://scrobble.mooned.de/u/alice/badge/pill.png?mode=top-artist&period=90d",
		},
		{
			name: "collage omits theme and accent",
			mod: func(c *MusicDiaryConfig) {
				c.Kind = "collage"
				c.Theme = "light"
				c.Accent = "4fd1b2"
				c.Grid = "5x1"
				c.Period = "month"
				c.Titles = false
				c.Plays = true
			},
			want: "https://scrobble.mooned.de/u/alice/badge/collage.png?grid=5x1&period=month&plays=1&titles=0",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			cfg := base
			tc.mod(&cfg)
			got, err := musicDiaryBadgeURL(cfg)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestParseMusicDiaryArgs(t *testing.T) {
	base := defaultMusicDiaryConfig()
	base.User = "alice"

	c1 := parseMusicDiaryArgs("collage 4x4 30d plays notitles", base)
	if c1.Kind != "collage" || c1.Grid != "4x4" || c1.Period != "30d" || !c1.Plays || c1.Titles {
		t.Fatalf("unexpected collage config: %+v", c1)
	}

	c2 := parseMusicDiaryArgs("albums month 8 light", base)
	if c2.Kind != "top" || c2.TopType != "albums" || c2.Period != "month" || c2.Limit != 8 || c2.Theme != "light" {
		t.Fatalf("unexpected top config: %+v", c2)
	}

	c3 := parseMusicDiaryArgs("stats", base)
	if c3.Kind != "stats" || c3.Period != "all" {
		t.Fatalf("stats should default to all time: %+v", c3)
	}
}

func TestFetchMusicDiaryBadge(t *testing.T) {
	var buf bytes.Buffer
	im := image.NewRGBA(image.Rect(0, 0, 4, 4))
	im.Set(0, 0, color.RGBA{255, 111, 78, 255})
	if err := png.Encode(&buf, im); err != nil {
		t.Fatal(err)
	}
	pngBytes := buf.Bytes()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/u/alice/badge/now-playing.png":
			w.Header().Set("Content-Type", "image/png")
			w.Write(pngBytes)
		case "/u/private/badge/now-playing.png":
			http.NotFound(w, r)
		default:
			w.Header().Set("Content-Type", "text/html")
			w.Write([]byte("<html>login</html>"))
		}
	}))
	defer srv.Close()

	dir := t.TempDir()

	p, err := fetchMusicDiaryBadge(context.Background(), srv.URL+"/u/alice/badge/now-playing.png", dir)
	if err != nil {
		t.Fatalf("valid badge fetch failed: %v", err)
	}
	if filepath.Ext(p) != ".png" {
		t.Fatalf("expected .png file, got %q", p)
	}
	got, err := os.ReadFile(p)
	if err != nil || !bytes.Equal(got, pngBytes) {
		t.Fatalf("saved PNG mismatch: err=%v, len=%d", err, len(got))
	}

	if _, err := fetchMusicDiaryBadge(context.Background(), srv.URL+"/u/private/badge/now-playing.png", dir); err == nil || !strings.Contains(err.Error(), "public") {
		t.Fatalf("expected helpful 404 error, got: %v", err)
	}

	if _, err := fetchMusicDiaryBadge(context.Background(), srv.URL+"/login", dir); err == nil || !strings.Contains(err.Error(), "not a PNG/JPEG") {
		t.Fatalf("expected non-image rejection, got: %v", err)
	}
}
