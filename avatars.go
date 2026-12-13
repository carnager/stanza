package main

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif"
	_ "image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Avatars fetches XMPP PEP / vCard avatars lazily, crops them to circles and
// caches them as PNGs on disk. Get never blocks; it returns "" until ready.
type Avatars struct {
	dir  string
	xmpp *XMPP

	mu     sync.Mutex
	known  map[string]string
	failed map[string]time.Time
	queued map[string]bool
	queue  chan string

	onLoaded func()
}

func NewAvatars(cacheDir string) *Avatars {
	a := &Avatars{
		dir:    filepath.Join(cacheDir, "avatars"),
		known:  map[string]string{},
		failed: map[string]time.Time{},
		queued: map[string]bool{},
		queue:  make(chan string, 4096),
	}
	os.MkdirAll(a.dir, 0o700)
	return a
}

func (a *Avatars) path(chatID string) string { return filepath.Join(a.dir, safeName(chatID)+".png") }

func (a *Avatars) Get(chatID string) string {
	chatID = bareJID(chatID)
	if chatID == "" {
		return ""
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if u, ok := a.known[chatID]; ok {
		return u
	}
	p := a.path(chatID)
	if st, err := os.Stat(p); err == nil {
		u := ""
		if st.Size() > 0 {
			u = "file://" + p
		}
		a.known[chatID] = u
		if time.Since(st.ModTime()) > 7*24*time.Hour {
			a.enqueueLocked(chatID)
		}
		return u
	}
	if t, ok := a.failed[chatID]; ok && time.Since(t) < 5*time.Minute {
		return ""
	}
	a.enqueueLocked(chatID)
	return ""
}

func (a *Avatars) SaveRaw(chatID string, data []byte) {
	chatID = bareJID(chatID)
	if chatID == "" || len(data) == 0 {
		return
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, circleCrop(img)); err != nil {
		return
	}
	p := a.path(chatID)
	tmp := p + ".tmp"
	if os.WriteFile(tmp, buf.Bytes(), 0o600) != nil || os.Rename(tmp, p) != nil {
		return
	}
	_ = os.WriteFile(a.originalPath(chatID), data, 0o600)
	_ = os.WriteFile(a.fullPath(chatID), buf.Bytes(), 0o600)
	url := "file://" + p + "?" + time.Now().Format("150405")
	a.mu.Lock()
	a.known[chatID] = url
	delete(a.failed, chatID)
	a.mu.Unlock()
	if a.onLoaded != nil {
		a.onLoaded()
	}
}

func (a *Avatars) enqueueLocked(chatID string) {
	if a.queued[chatID] {
		return
	}
	select {
	case a.queue <- chatID:
		a.queued[chatID] = true
	default:
	}
}

func (a *Avatars) RetryFailed() {
	a.mu.Lock()
	for chatID := range a.failed {
		delete(a.failed, chatID)
		a.enqueueLocked(chatID)
	}
	a.mu.Unlock()
}

func (a *Avatars) Invalidate(chatID string) {
	chatID = bareJID(chatID)
	os.Remove(a.path(chatID))
	os.Remove(a.fullPath(chatID))
	os.Remove(a.originalPath(chatID))
	a.mu.Lock()
	delete(a.known, chatID)
	delete(a.failed, chatID)
	a.enqueueLocked(chatID)
	a.mu.Unlock()
}

func (a *Avatars) Run() {
	for chatID := range a.queue {
		url, ok := a.fetch(chatID)
		a.mu.Lock()
		delete(a.queued, chatID)
		if ok {
			a.known[chatID] = url
			delete(a.failed, chatID)
		} else {
			a.failed[chatID] = time.Now()
		}
		a.mu.Unlock()
		if ok && url != "" && a.onLoaded != nil {
			a.onLoaded()
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func (a *Avatars) fetch(chatID string) (string, bool) {
	if a.xmpp == nil || !a.xmpp.IsConnected() {
		return "", false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	data, notSet, err := a.xmpp.FetchAvatarBytes(ctx, chatID)
	p := a.path(chatID)
	if notSet {
		os.WriteFile(p, nil, 0o600)
		return "", true
	}
	if err != nil || len(data) == 0 {
		return "", false
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return "", false
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, circleCrop(img)); err != nil {
		return "", false
	}
	tmp := p + ".tmp"
	if os.WriteFile(tmp, buf.Bytes(), 0o600) != nil || os.Rename(tmp, p) != nil {
		return "", false
	}
	_ = os.WriteFile(a.originalPath(chatID), data, 0o600)
	_ = os.WriteFile(a.fullPath(chatID), buf.Bytes(), 0o600)
	return "file://" + p + "?" + time.Now().Format("150405"), true
}

func (a *Avatars) fullPath(chatID string) string {
	return filepath.Join(a.dir, safeName(chatID)+"_full.png")
}

func (a *Avatars) originalPath(chatID string) string {
	return filepath.Join(a.dir, safeName(chatID)+"_orig.jpg")
}

func (a *Avatars) Original(chatID string) (string, error) {
	chatID = bareJID(chatID)
	p := a.originalPath(chatID)
	if _, err := a.Full(chatID); err != nil {
		if _, serr := os.Stat(p); serr == nil {
			return p, nil
		}
		return "", err
	}
	if st, err := os.Stat(p); err != nil || st.Size() == 0 {
		return "", nil
	}
	return p, nil
}

func (a *Avatars) Full(chatID string) (string, error) {
	chatID = bareJID(chatID)
	p := a.fullPath(chatID)
	orig := a.originalPath(chatID)
	if st, err := os.Stat(p); err == nil && time.Since(st.ModTime()) < 24*time.Hour {
		if st.Size() == 0 {
			return "", nil
		}
		if _, err := os.Stat(orig); err == nil {
			return p, nil
		}
	}
	if a.xmpp == nil || !a.xmpp.IsConnected() {
		return "", errors.New("not connected")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	data, notSet, err := a.xmpp.FetchAvatarBytes(ctx, chatID)
	if notSet {
		os.WriteFile(p, nil, 0o600)
		os.Remove(orig)
		return "", nil
	}
	if err != nil {
		return "", err
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, circleCrop(img)); err != nil {
		return "", err
	}
	if err := os.WriteFile(orig, data, 0o600); err != nil {
		return "", err
	}
	return p, os.WriteFile(p, buf.Bytes(), 0o600)
}

type circleMask struct{ r int }

func (c circleMask) ColorModel() color.Model { return color.AlphaModel }
func (c circleMask) Bounds() image.Rectangle { return image.Rect(0, 0, 2*c.r, 2*c.r) }
func (c circleMask) At(x, y int) color.Color {
	hits := 0
	for _, o := range [][2]float64{{.25, .25}, {.75, .25}, {.25, .75}, {.75, .75}} {
		dx, dy := float64(x)+o[0]-float64(c.r), float64(y)+o[1]-float64(c.r)
		if dx*dx+dy*dy <= float64(c.r*c.r) {
			hits++
		}
	}
	return color.Alpha{uint8(hits * 255 / 4)}
}

func circleCrop(src image.Image) image.Image {
	b := src.Bounds()
	size := min(b.Dx(), b.Dy())
	off := image.Pt(b.Min.X+(b.Dx()-size)/2, b.Min.Y+(b.Dy()-size)/2)
	dst := image.NewRGBA(image.Rect(0, 0, size, size))
	draw.DrawMask(dst, dst.Bounds(), src, off, circleMask{size / 2}, image.Point{}, draw.Over)
	return dst
}
