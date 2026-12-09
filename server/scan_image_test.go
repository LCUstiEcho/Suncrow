package server

import (
	"image"
	"image/color"
	"image/jpeg"
	"os"
	"path/filepath"
	"testing"
)

func TestScreenshotLooksBlank(t *testing.T) {
	solid := image.NewRGBA(image.Rect(0, 0, 320, 200))
	for y := 0; y < 200; y++ {
		for x := 0; x < 320; x++ {
			solid.Set(x, y, color.RGBA{255, 255, 255, 255})
		}
	}
	if blank, reason := screenshotLooksBlank(solid); !blank {
		t.Fatalf("solid image accepted: %s", reason)
	}

	page := image.NewRGBA(image.Rect(0, 0, 320, 200))
	for y := 0; y < 200; y++ {
		for x := 0; x < 320; x++ {
			page.Set(x, y, color.RGBA{245, 248, 252, 255})
		}
	}
	for y := 40; y < 48; y++ {
		for x := 24; x < 260; x++ {
			page.Set(x, y, color.RGBA{24, 32, 48, 255})
		}
	}
	for y := 70; y < 120; y++ {
		for x := 24; x < 180; x++ {
			page.Set(x, y, color.RGBA{40, 120, 220, 255})
		}
	}
	if blank, reason := screenshotLooksBlank(page); blank {
		t.Fatalf("content page rejected: %s", reason)
	}
}

func TestWriteScreenshotThumbnail(t *testing.T) {
	dir := t.TempDir()
	original := filepath.Join(dir, "shot.png")
	img := image.NewRGBA(image.Rect(0, 0, 1600, 1000))
	for y := 0; y < 1000; y++ {
		for x := 0; x < 1600; x++ {
			img.Set(x, y, color.RGBA{uint8(x % 256), uint8(y % 256), 128, 255})
		}
	}
	thumbPath, err := writeScreenshotThumbnail(img, original)
	if err != nil {
		t.Fatalf("write thumbnail: %v", err)
	}
	if thumbPath != original+".thumb.jpg" {
		t.Fatalf("unexpected thumbnail path %q", thumbPath)
	}
	f, err := os.Open(thumbPath)
	if err != nil {
		t.Fatalf("open thumbnail: %v", err)
	}
	defer f.Close()
	got, format, err := image.Decode(f)
	if err != nil {
		t.Fatalf("decode thumbnail: %v", err)
	}
	if format != "jpeg" {
		t.Fatalf("thumbnail format = %q, want jpeg", format)
	}
	b := got.Bounds()
	if b.Dx() > screenshotThumbMaxWidth || b.Dy() > screenshotThumbMaxHeight {
		t.Fatalf("thumbnail too large: %dx%d", b.Dx(), b.Dy())
	}
	if b.Dx() != screenshotThumbMaxWidth || b.Dy() != screenshotThumbMaxWidth*screenshotThumbAspectH/screenshotThumbAspectW {
		t.Fatalf("thumbnail size = %dx%d, want 480x270", b.Dx(), b.Dy())
	}
	if screenshotThumbnailStale(original) {
		t.Fatal("fresh thumbnail reported as stale")
	}
}

func TestWriteScreenshotThumbnailCropsFullPage(t *testing.T) {
	dir := t.TempDir()
	original := filepath.Join(dir, "full-page.png")
	img := image.NewRGBA(image.Rect(0, 0, 1280, 12375))
	for y := 0; y < 12375; y += 25 {
		for x := 0; x < 1280; x += 25 {
			img.Set(x, y, color.RGBA{uint8(x % 256), uint8(y % 256), 96, 255})
		}
	}
	thumbPath, err := writeScreenshotThumbnail(img, original)
	if err != nil {
		t.Fatalf("write thumbnail: %v", err)
	}
	f, err := os.Open(thumbPath)
	if err != nil {
		t.Fatalf("open thumbnail: %v", err)
	}
	defer f.Close()
	got, _, err := image.Decode(f)
	if err != nil {
		t.Fatalf("decode thumbnail: %v", err)
	}
	b := got.Bounds()
	if b.Dx() != screenshotThumbMaxWidth || b.Dy() != screenshotThumbMaxWidth*screenshotThumbAspectH/screenshotThumbAspectW {
		t.Fatalf("full-page thumbnail size = %dx%d, want 480x270", b.Dx(), b.Dy())
	}
}

func TestScreenshotThumbnailStaleDetectsNarrowLegacyThumb(t *testing.T) {
	dir := t.TempDir()
	legacy := filepath.Join(dir, "shot.png")
	thumb := legacy + ".thumb.jpg"
	narrow := image.NewRGBA(image.Rect(0, 0, 33, 320))
	f, err := os.Create(thumb)
	if err != nil {
		t.Fatalf("create thumbnail: %v", err)
	}
	if err := jpeg.Encode(f, narrow, nil); err != nil {
		_ = f.Close()
		t.Fatalf("encode thumbnail: %v", err)
	}
	if err := f.Close(); err != nil {
		t.Fatalf("close thumbnail: %v", err)
	}
	if !screenshotThumbnailStale(legacy) {
		t.Fatal("narrow legacy thumbnail was not reported as stale")
	}
}
