package main

import (
	"errors"
	"os"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

// "/np" sends what Melody is playing: the album cover with a caption, or just
// the caption when there is no local cover. Only Melody is asked, so a video in a
// browser tab can never end up in a chat.
const melodyBus = "org.mpris.MediaPlayer2.melody"

func isNowPlaying(text string) bool { return strings.EqualFold(text, "/np") }

// track is what Melody reports as playing.
type track struct{ Artist, Title, Album, Cover string }

// Text is the one-line form, used as the message when there's no banner.
func (t track) Text() string { return formatNowPlaying(t.Artist, t.Title, t.Album) }

func melodyNowPlaying() (track, error) {
	conn, err := dbus.SessionBus()
	if err != nil {
		return track{}, err
	}
	obj := conn.Object(melodyBus, "/org/mpris/MediaPlayer2")
	get := func(name string) (dbus.Variant, error) {
		var v dbus.Variant
		done := make(chan error, 1)
		go func() {
			done <- obj.Call("org.freedesktop.DBus.Properties.Get", 0, "org.mpris.MediaPlayer2.Player", name).Store(&v)
		}()
		select {
		case err := <-done:
			return v, err
		case <-time.After(2 * time.Second):
			return v, errors.New("Melody isn't responding")
		}
	}
	status, err := get("PlaybackStatus")
	if err != nil {
		return track{}, errors.New("Melody isn't running")
	}
	if s, _ := status.Value().(string); s == "Stopped" {
		return track{}, errors.New("nothing is playing in Melody")
	}
	mv, err := get("Metadata")
	if err != nil {
		return track{}, err
	}
	meta, _ := mv.Value().(map[string]dbus.Variant)
	str := func(k string) string {
		switch v := meta[k].Value().(type) {
		case string:
			return v
		case []string:
			return strings.Join(v, ", ")
		}
		return ""
	}
	t := track{str("xesam:artist"), str("xesam:title"), str("xesam:album"), localCover(str("mpris:artUrl"))}
	if t.Text() == "" {
		return track{}, errors.New("nothing is playing in Melody")
	}
	return t, nil
}

// localCover gives the cover's path when it is a local file; a remote art URL
// is never fetched.
func localCover(artURL string) string {
	if !strings.HasPrefix(artURL, "file://") {
		return ""
	}
	p := localPath(artURL)
	if st, err := os.Stat(p); err != nil || !st.Mode().IsRegular() {
		return ""
	}
	return p
}

// formatNowPlaying gives one line like
// `🎶 Listening to **Artist** – *Title* (from album "Album")`, using composer
// markdown that converts to Signal BodyRange spans on send.
func formatNowPlaying(artist, title, album string) string {
	oneLine := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	artist, title, album = oneLine(artist), oneLine(title), oneLine(album)
	if title == "" {
		return ""
	}
	s := "🎶 Listening to "
	if artist != "" {
		s += wrapMarker(artist, "**") + " – "
	}
	s += wrapMarker(title, "*")
	if album != "" {
		s += ` (from album "` + album + `")`
	}
	return s
}

// wrapMarker formats s with a markdown marker, unless s already contains it.
func wrapMarker(s, m string) string {
	if strings.Contains(s, m) || (m == "*" && strings.Contains(s, "*")) {
		return s
	}
	return m + s + m
}
