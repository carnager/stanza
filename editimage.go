package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	qt "github.com/mappu/miqt/qt6"
)

// Edits made in the attachment editor, in pixels of the upright image (EXIF
// rotation applied). The QML preview draws the same operations with the same
// geometry, so what is sent matches what was seen. Blurs are applied first,
// then the drawings in order, then the crop.
type imageEdits struct {
	Crop []float64 `json:"crop"` // x, y, w, h; empty = whole image
	Ops  []imageOp `json:"ops"`
}

type imageOp struct {
	T    string    `json:"t"` // pen | arrow | text | blur
	C    string    `json:"c"` // color
	W    float64   `json:"w"` // stroke width
	P    []float64 `json:"p"` // pen: x,y,x,y…; arrow: x1,y1,x2,y2; blur: x,y,w,h
	S    float64   `json:"s"` // text pixel size
	Text string    `json:"text"`
}

func (e imageEdits) empty() bool { return len(e.Crop) != 4 && len(e.Ops) == 0 }

// blurBlock must match the QML preview: blurs keep about 40 blocks across
// the long side of the image.
func blurBlock(w, h int) float64 { return math.Max(4, math.Round(float64(max(w, h))/40)) }

// textOutline gives the outline drawn around text so it stays readable on
// any background: dark around light colors, light around dark ones.
func textOutline(c *qt.QColor) *qt.QColor {
	if 0.299*float64(c.Red())+0.587*float64(c.Green())+0.114*float64(c.Blue()) > 140 {
		return qt.NewQColor11(0, 0, 0, 140)
	}
	return qt.NewQColor11(255, 255, 255, 170)
}

const editFont = "Sans"

// renderEdits writes the edited picture next to the cache and returns its path.
func renderEdits(src string, e imageEdits, outDir string) (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	img, err := loadUpright(src)
	if err != nil {
		return "", err
	}
	W, H := img.Width(), img.Height()

	p := qt.NewQPainter2(img.QPaintDevice)
	p.SetRenderHint2(qt.QPainter__Antialiasing, true)
	p.SetRenderHint2(qt.QPainter__SmoothPixmapTransform, true)

	block := blurBlock(W, H)
	for _, op := range e.Ops {
		if op.T != "blur" || len(op.P) != 4 {
			continue
		}
		x0, y0, big := blurRegion(img, op.P, block)
		if big == nil {
			continue
		}
		p.DrawImage9(x0, y0, big)
	}

	for _, op := range e.Ops {
		col := qt.NewQColor6(op.C)
		brush := qt.NewQBrush3(col)
		switch op.T {
		case "pen":
			if len(op.P) < 2 {
				break
			}
			path := qt.NewQPainterPath()
			path.MoveTo2(op.P[0], op.P[1])
			if len(op.P) == 2 { // a single click is a dot
				path.LineTo2(op.P[0]+0.01, op.P[1])
			}
			for i := 2; i+1 < len(op.P); i += 2 {
				path.LineTo2(op.P[i], op.P[i+1])
			}
			pen := qt.NewQPen8(brush, op.W, qt.SolidLine, qt.RoundCap, qt.RoundJoin)
			p.StrokePath(path, pen)
			pen.Delete()
			path.Delete()
		case "arrow":
			if len(op.P) != 4 {
				break
			}
			line, head := arrowGeometry(op.P[0], op.P[1], op.P[2], op.P[3], op.W)
			path := qt.NewQPainterPath()
			path.MoveTo2(line[0], line[1])
			path.LineTo2(line[2], line[3])
			pen := qt.NewQPen8(brush, op.W, qt.SolidLine, qt.RoundCap, qt.RoundJoin)
			p.StrokePath(path, pen)
			tri := qt.NewQPainterPath()
			tri.MoveTo2(head[0], head[1])
			tri.LineTo2(head[2], head[3])
			tri.LineTo2(head[4], head[5])
			tri.CloseSubpath()
			edge := qt.NewQPen8(brush, op.W*0.5, qt.SolidLine, qt.RoundCap, qt.RoundJoin)
			p.StrokePath(tri, edge)
			p.FillPath(tri, brush)
			edge.Delete()
			pen.Delete()
			path.Delete()
			tri.Delete()
		case "text":
			if len(op.P) != 2 || strings.TrimSpace(op.Text) == "" {
				break
			}
			font := qt.NewQFont2(editFont)
			font.SetPixelSize(max(1, int(math.Round(op.S))))
			font.SetBold(true)
			fm := qt.NewQFontMetricsF(font)
			path := qt.NewQPainterPath()
			for i, l := range strings.Split(op.Text, "\n") {
				path.AddText2(op.P[0], op.P[1]+fm.Ascent()+float64(i)*fm.LineSpacing(), font, l)
			}
			oc := textOutline(col)
			ob := qt.NewQBrush3(oc)
			out := qt.NewQPen8(ob, op.S/7, qt.SolidLine, qt.RoundCap, qt.RoundJoin)
			p.StrokePath(path, out)
			p.FillPath(path, brush)
			out.Delete()
			ob.Delete()
			oc.Delete()
			path.Delete()
			fm.Delete()
			font.Delete()
		}
		brush.Delete()
		col.Delete()
	}
	p.End()
	p.Delete()

	final := img
	if len(e.Crop) == 4 {
		x0, y0 := clampI(e.Crop[0], 0, W), clampI(e.Crop[1], 0, H)
		x1, y1 := clampI(e.Crop[0]+e.Crop[2], 0, W), clampI(e.Crop[1]+e.Crop[3], 0, H)
		if x1-x0 >= 1 && y1-y0 >= 1 {
			final = img.Copy2(x0, y0, x1-x0, y1-y0)
		}
	}

	base := strings.TrimSuffix(filepath.Base(src), filepath.Ext(src))
	stamp := time.Now().Format("150405")
	if strings.EqualFold(filepath.Ext(src), ".png") && final.HasAlphaChannel() {
		out := filepath.Join(outDir, fmt.Sprintf("%s-edited-%s.png", base, stamp))
		if !final.Save2(out, "PNG") {
			return "", errors.New("can't write " + out)
		}
		return out, nil
	}
	out := filepath.Join(outDir, fmt.Sprintf("%s-edited-%s.jpg", base, stamp))
	if !final.Save3(out, "JPG", 92) {
		return "", errors.New("can't write " + out)
	}
	return out, nil
}

// arrowGeometry gives the shaft (x1,y1,x2,y2) and the head triangle (tip,
// left, right) of an arrow from a to b. Same math as the QML preview.
func arrowGeometry(ax, ay, bx, by, w float64) (line [4]float64, head [6]float64) {
	dx, dy := bx-ax, by-ay
	l := math.Hypot(dx, dy)
	if l < 0.001 {
		l = 0.001
	}
	ux, uy := dx/l, dy/l
	hl := math.Min(w*4.5, l*0.6)
	hw := hl * 0.6
	baseX, baseY := bx-ux*hl, by-uy*hl
	line = [4]float64{ax, ay, bx - ux*hl*0.8, by - uy*hl*0.8}
	head = [6]float64{bx, by, baseX - uy*hw, baseY + ux*hw, baseX + uy*hw, baseY - ux*hw}
	return
}

// loadUpright reads a picture with its EXIF rotation applied, in a format
// QPainter draws on quickly. The result is owned by Go's GC.
func loadUpright(src string) (*qt.QImage, error) {
	rd := qt.NewQImageReader3(src)
	defer rd.Delete()
	rd.SetAutoTransform(true)
	orig := rd.Read()
	if orig.IsNull() {
		return nil, errors.New("can't read image: " + rd.ErrorString())
	}
	return orig.ConvertToFormat(qt.QImage__Format_ARGB32_Premultiplied), nil
}

// blurRegion returns the blurred area r (x, y, w, h) of img and where it goes;
// nil if the area is empty. Images returned by value are owned by Go's GC.
func blurRegion(img *qt.QImage, r []float64, block float64) (int, int, *qt.QImage) {
	W, H := img.Width(), img.Height()
	x0, y0 := clampI(r[0], 0, W), clampI(r[1], 0, H)
	x1, y1 := clampI(r[0]+r[2], 0, W), clampI(r[1]+r[3], 0, H)
	w, h := x1-x0, y1-y0
	if w < 2 || h < 2 {
		return 0, 0, nil
	}
	small := img.Copy2(x0, y0, w, h).Scaled3(max(1, int(math.Round(float64(w)/block))), max(1, int(math.Round(float64(h)/block))),
		qt.IgnoreAspectRatio, qt.SmoothTransformation)
	return x0, y0, small.Scaled3(w, h, qt.IgnoreAspectRatio, qt.SmoothTransformation)
}

// blurPreview renders one blur area the way it will be sent, for the editor
// to show. The decoded picture is kept for the next area of the same file.
var blurCache struct {
	sync.Mutex
	src string
	img *qt.QImage
}

func blurPreview(src string, r []float64, outDir string) (string, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	blurCache.Lock()
	defer blurCache.Unlock()
	if blurCache.src != src {
		img, err := loadUpright(src)
		if err != nil {
			return "", err
		}
		blurCache.src, blurCache.img = src, img
	}
	img := blurCache.img
	_, _, big := blurRegion(img, r, blurBlock(img.Width(), img.Height()))
	if big == nil {
		return "", errors.New("empty area")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", err
	}
	out := filepath.Join(outDir, fmt.Sprintf("blur-%d.png", time.Now().UnixNano()))
	if !big.Save2(out, "PNG") {
		return "", errors.New("can't write " + out)
	}
	return out, nil
}

func clampI(v float64, lo, hi int) int {
	return max(lo, min(hi, int(math.Round(v))))
}

func parseEdits(s string) (imageEdits, error) {
	var e imageEdits
	err := json.Unmarshal([]byte(s), &e)
	return e, err
}
