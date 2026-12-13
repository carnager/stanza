package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"time"

	qt "github.com/mappu/miqt/qt6"
)

// The /np banner: wide and short, so it takes little room in a chat. The
// cover sits on the left over a blurred, darkened copy of itself; title,
// artist and album on the right.
const (
	bannerW, bannerH = 1000, 340
	bannerPad        = 34
	bannerFont       = "Inter"
)

// bannerLine is one line of banner text.
type bannerLine struct {
	text   string
	px     int
	weight qt.QFont__Weight
	color  [4]int
	gap    float64 // space above the line
	space  float64 // letter spacing in px
}

func bannerLines(t track) []bannerLine {
	lines := []bannerLine{{"NOW PLAYING", 19, qt.QFont__DemiBold, [4]int{245, 164, 98, 255}, 0, 2.5}}
	lines = append(lines, bannerLine{t.Title, 46, qt.QFont__Bold, [4]int{255, 255, 255, 255}, 10, 0})
	if t.Artist != "" {
		lines = append(lines, bannerLine{t.Artist, 32, qt.QFont__Medium, [4]int{255, 255, 255, 225}, 6, 0})
	}
	if t.Album != "" {
		lines = append(lines, bannerLine{t.Album, 24, qt.QFont__Normal, [4]int{255, 255, 255, 150}, 8, 0})
	}
	return lines
}

// renderBanner draws the banner for t (which must have a Cover) and returns
// the path of the written JPEG.
func renderBanner(t track, outDir string) (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	cover, err := loadUpright(t.Cover)
	if err != nil {
		return "", err
	}
	img := qt.NewQImage3(bannerW, bannerH, qt.QImage__Format_RGB32)
	defer img.Delete()
	p := qt.NewQPainter2(img.QPaintDevice)
	p.SetRenderHint2(qt.QPainter__Antialiasing, true)
	p.SetRenderHint2(qt.QPainter__SmoothPixmapTransform, true)
	p.SetRenderHint2(qt.QPainter__TextAntialiasing, true)

	// background: the cover washed out to its colors, then darkened so white
	// text reads on any cover
	wash := cover.Scaled3(16, 16, qt.KeepAspectRatioByExpanding, qt.SmoothTransformation).
		Scaled3(bannerW, bannerW, qt.IgnoreAspectRatio, qt.SmoothTransformation)
	p.DrawImage9(0, -(bannerW-bannerH)/2, wash)
	grad := qt.NewQLinearGradient3(0, 0, bannerW, 0)
	for _, s := range []struct {
		at float64
		a  int
	}{{0, 110}, {0.35, 150}, {1, 185}} {
		c := qt.NewQColor11(0, 0, 0, s.a)
		grad.SetColorAt(s.at, c)
		c.Delete()
	}
	gb := qt.NewQBrush10(grad.QGradient)
	p.FillRect2(0, 0, bannerW, bannerH, gb)
	gb.Delete()
	grad.Delete()

	// cover with a soft shadow and rounded corners
	side := float64(bannerH - 2*bannerPad)
	x0, y0 := float64(bannerPad), float64(bannerPad)
	p.SetPenWithStyle(qt.NoPen)
	for i := 1; i <= 6; i++ {
		c := qt.NewQColor11(0, 0, 0, 14)
		b := qt.NewQBrush3(c)
		p.SetBrush(b)
		g := float64(i) * 1.5
		r := qt.NewQRectF4(x0-g, y0-g+4, side+2*g, side+2*g)
		p.DrawRoundedRect(r, 14+g, 14+g)
		r.Delete()
		b.Delete()
		c.Delete()
	}
	clip := qt.NewQPainterPath()
	clip.AddRoundedRect2(x0, y0, side, side, 14, 14)
	p.Save()
	p.SetClipPath(clip)
	sq := cover.Scaled3(int(side), int(side), qt.KeepAspectRatioByExpanding, qt.SmoothTransformation)
	p.DrawImage9(int(x0)-(sq.Width()-int(side))/2, int(y0)-(sq.Height()-int(side))/2, sq)
	p.Restore()
	clip.Delete()

	// text, centered vertically next to the cover
	tx := x0 + side + 40
	maxW := bannerW - tx - 40
	type laid struct {
		l    bannerLine
		font *qt.QFont
		fm   *qt.QFontMetricsF
	}
	var ls []laid
	total := 0.0
	for _, l := range bannerLines(t) {
		f := qt.NewQFont2(bannerFont)
		f.SetPixelSize(l.px)
		f.SetWeight(l.weight)
		if l.space != 0 {
			f.SetLetterSpacing(qt.QFont__AbsoluteSpacing, l.space)
		}
		fm := qt.NewQFontMetricsF(f)
		ls = append(ls, laid{l, f, fm})
		total += l.gap + fm.Height()
	}
	y := (bannerH - total) / 2
	for _, d := range ls {
		y += d.l.gap
		c := qt.NewQColor11(d.l.color[0], d.l.color[1], d.l.color[2], d.l.color[3])
		p.SetPen(c)
		p.SetFont(d.font)
		pt := qt.NewQPointF3(tx, y+d.fm.Ascent())
		p.DrawText(pt, d.fm.ElidedText(d.l.text, qt.ElideRight, maxW))
		pt.Delete()
		c.Delete()
		y += d.fm.Height()
		d.fm.Delete()
		d.font.Delete()
	}
	p.End()
	p.Delete()

	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", err
	}
	out := filepath.Join(outDir, fmt.Sprintf("np-%d.jpg", time.Now().UnixNano()))
	if !img.Save3(out, "JPG", 95) {
		return "", errors.New("can't write " + out)
	}
	return out, nil
}
