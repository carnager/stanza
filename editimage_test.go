package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	qt "github.com/mappu/miqt/qt6"
)

func init() { runtime.LockOSThread() }

func TestMain(m *testing.M) {
	os.Setenv("QT_QPA_PLATFORM", "offscreen")
	app := qt.NewQGuiApplication(os.Args)
	code := m.Run()
	app.Delete()
	os.Exit(code)
}

func pixel(t *testing.T, img *qt.QImage, x, y int) (int, int, int) {
	t.Helper()
	c := img.PixelColor(x, y) // owned by Go's GC
	return c.Red(), c.Green(), c.Blue()
}

func TestRenderEdits(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "in.png")
	// stripes one pixel wide: a blur must wash them out to grey
	img := qt.NewQImage3(400, 200, qt.QImage__Format_RGB32)
	for y := 0; y < 200; y++ {
		for x := 0; x < 400; x++ {
			v := 0
			if x%2 == 0 {
				v = 255
			}
			img.SetPixel(x, y, uint(0xff000000|v<<16|v<<8|v))
		}
	}
	if !img.Save(src) {
		t.Fatal("save")
	}
	e := imageEdits{
		Crop: []float64{10, 20, 300, 150},
		Ops: []imageOp{
			{T: "blur", P: []float64{200, 50, 100, 100}},
			{T: "pen", C: "#ff0000", W: 10, P: []float64{20, 40, 120, 40}},
			{T: "arrow", C: "#00ff00", W: 6, P: []float64{30, 160, 150, 160}},
			{T: "text", C: "#0000ff", S: 30, P: []float64{30, 60}, Text: "Hi\nthere"},
		},
	}
	out, err := renderEdits(src, e, dir)
	if err != nil {
		t.Fatal(err)
	}
	got := qt.NewQImage8(out)
	if got.Width() != 300 || got.Height() != 150 {
		t.Fatalf("crop: got %dx%d", got.Width(), got.Height())
	}
	// blur: crop offset (10,20), so image (250,100) is (240,80)
	for _, x := range []int{240, 241} {
		r, g, b := pixel(t, got, x, 80)
		if r < 90 || r > 165 || g < 90 || g > 165 || b < 90 || b > 165 {
			t.Errorf("blurred pixel %d = %d,%d,%d, want mid grey", x, r, g, b)
		}
	}
	// outside the blur the stripes stay sharp
	if r, _, _ := pixel(t, got, 160, 140); r != 0 && r != 255 {
		r2, _, _ := pixel(t, got, 161, 140)
		if r2 != 0 && r2 != 255 {
			t.Errorf("unblurred area changed: %d %d", r, r2)
		}
	}
	// pen stroke at image (70,40) -> (60,20)
	if r, g, b := pixel(t, got, 60, 20); r < 200 || g > 60 || b > 60 {
		t.Errorf("pen pixel = %d,%d,%d, want red", r, g, b)
	}
	// arrow shaft at image (80,160) -> (70,140)
	if r, g, b := pixel(t, got, 70, 140); g < 200 || r > 60 || b > 60 {
		t.Errorf("arrow pixel = %d,%d,%d, want green", r, g, b)
	}
}

func TestRenderEditsKeepsExtension(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "photo.jpg")
	img := qt.NewQImage3(64, 48, qt.QImage__Format_RGB32)
	img.Fill2(qt.Gray)
	img.Save(src)
	out, err := renderEdits(src, imageEdits{Crop: []float64{0, 0, 32, 32}}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Ext(out) != ".jpg" {
		t.Errorf("got %s", out)
	}
	if (imageEdits{}).empty() != true || (imageEdits{Crop: []float64{0, 0, 1, 1}}).empty() {
		t.Error("empty()")
	}
}

func TestRenderBanner(t *testing.T) {
	dir := t.TempDir()
	cover := filepath.Join(dir, "cover.png")
	img := qt.NewQImage3(128, 128, qt.QImage__Format_RGB32)
	img.Fill2(qt.Red)
	if !img.Save2(cover, "PNG") {
		t.Fatal("save cover")
	}
	img.Delete()
	tr := track{"Dinosaur Jr.", "Blowin’ Up", "There Near", cover}
	if d := os.Getenv("STANZA_BANNER_COVER"); d != "" {
		tr.Cover = d
	}
	out, err := renderBanner(tr, filepath.Join(dir, "np"))
	if err != nil {
		t.Fatal(err)
	}
	got := qt.NewQImage8(out)
	defer got.Delete()
	if got.Width() != bannerW || got.Height() != bannerH {
		t.Fatalf("banner is %dx%d", got.Width(), got.Height())
	}
	if r, g, b := pixel(t, got, bannerPad+20, bannerH/2); r < 200 || g > 60 || b > 60 {
		t.Errorf("cover pixel = %d,%d,%d, want red", r, g, b)
	}
	if d := os.Getenv("STANZA_BANNER_OUT"); d != "" {
		os.Rename(out, d)
	}
}
