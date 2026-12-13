package main

import (
	"os"
	"path/filepath"
	"testing"

	qt "github.com/mappu/miqt/qt6"
)

func TestClipboardFilesUrls(t *testing.T) {
	dir := t.TempDir()
	f1 := filepath.Join(dir, "one.png")
	f2 := filepath.Join(dir, "two #2.jpg")
	sub := filepath.Join(dir, "subdir")
	if err := os.WriteFile(f1, []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f2, []byte("b"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}

	md := qt.NewQMimeData()
	defer md.Delete()
	img := qt.NewQImage3(4, 4, qt.QImage__Format_ARGB32)
	defer img.Delete()
	md.SetImageData(img.ToQVariant())
	md.SetUrls([]qt.QUrl{
		*qt.QUrl_FromLocalFile(f1),
		*qt.NewQUrl3("https://example.com/pic.png"),
		*qt.QUrl_FromLocalFile(sub),
		*qt.QUrl_FromLocalFile(filepath.Join(dir, "missing.png")),
		*qt.QUrl_FromLocalFile(f2),
	})

	got := clipboardFiles(md, func() *qt.QImage {
		t.Fatal("imgFn should not be called when local file URLs are present")
		return nil
	}, dir)

	if len(got) != 2 {
		t.Fatalf("got %d files (%v), want 2", len(got), got)
	}
	if localPath(got[0]) != f1 || localPath(got[1]) != f2 {
		t.Fatalf("local paths = [%q, %q], want [%q, %q]", localPath(got[0]), localPath(got[1]), f1, f2)
	}
}

func TestClipboardFilesImageFallback(t *testing.T) {
	dir := t.TempDir()
	img := qt.NewQImage3(4, 4, qt.QImage__Format_ARGB32)
	defer img.Delete()

	md := qt.NewQMimeData()
	defer md.Delete()
	// Mimic browser "Copy Image": non-local URL + image data.
	md.SetUrls([]qt.QUrl{*qt.NewQUrl3("https://example.com/image.png")})
	md.SetImageData(img.ToQVariant())

	got := clipboardFiles(md, func() *qt.QImage { return img }, dir)
	if len(got) != 1 {
		t.Fatalf("got %d files (%v), want 1", len(got), got)
	}
	p := localPath(got[0])
	if filepath.Dir(p) != dir {
		t.Fatalf("saved path %q not inside %q", p, dir)
	}
	if fi, err := os.Stat(p); err != nil || fi.Size() == 0 {
		t.Fatalf("saved image missing or empty: %v", err)
	}
}

func TestClipboardFilesPlainText(t *testing.T) {
	dir := t.TempDir()
	md := qt.NewQMimeData()
	defer md.Delete()
	md.SetText("hello world")

	if got := clipboardFiles(md, nil, dir); len(got) != 0 {
		t.Fatalf("got %v, want empty for plain text", got)
	}
	if got := clipboardFiles(nil, nil, dir); len(got) != 0 {
		t.Fatalf("got %v, want empty for nil mime data", got)
	}
}
