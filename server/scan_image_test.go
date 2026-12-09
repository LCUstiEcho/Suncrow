package server

import (
	"image"
	"image/color"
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
