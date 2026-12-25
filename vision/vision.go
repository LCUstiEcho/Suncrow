// Package vision implements the side-channel image understanding behind
// Suncrow's inspect_image / solve_captcha tools.
//
// The main agent runs on a text-only Provider (Norma's ContentBlock has no
// image type), so images never enter the agent message protocol. A tool handler
// normalizes an untrusted image and sends one standalone, tool-less multimodal
// request to the model the run is already using; only text comes back.
package vision

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"

	_ "golang.org/x/image/webp"
)

const (
	// MaxInputBytes caps the raw file read from the run directory (the same
	// 10 MiB ask_operator applies to chat screenshots) and the normalized
	// bytes handed to the model.
	MaxInputBytes = 10 << 20
	// MaxSide and MaxPixels bound the decode from the header, before any pixel
	// memory is allocated, so a decompression bomb is refused cheaply.
	MaxSide   = 4096
	MaxPixels = 16_000_000
)

var (
	ErrTooLarge      = errors.New("image exceeds the size limit")
	ErrUnsupported   = errors.New("unsupported image format")
	ErrInvalidImage  = errors.New("not a readable image")
	ErrTooManyPixels = errors.New("image dimensions exceed the limit")
)

// Image is one validated, metadata-free image ready for the model.
type Image struct {
	Data          []byte // normalized bytes actually sent
	MIME          string // image/png or image/jpeg
	Width, Height int
	SHA256        string // hex digest of Data
}

// Normalize validates raw image bytes and returns a re-encoded copy with no
// EXIF, comments or trailing container data. PNG stays PNG, JPEG stays JPEG
// (quality 92) and WebP becomes PNG; anything else is refused. Re-encoding is
// what makes "what was validated" and "what is sent" the same bytes, and keeps
// untrusted container metadata from leaving the host.
func Normalize(raw []byte) (Image, error) {
	if len(raw) == 0 {
		return Image{}, ErrInvalidImage
	}
	if len(raw) > MaxInputBytes {
		return Image{}, fmt.Errorf("%w: %d bytes (max %d)", ErrTooLarge, len(raw), MaxInputBytes)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		if errors.Is(err, image.ErrFormat) {
			return Image{}, ErrUnsupported
		}
		return Image{}, ErrInvalidImage
	}
	switch format {
	case "jpeg", "png", "webp":
	default:
		return Image{}, ErrUnsupported
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return Image{}, ErrInvalidImage
	}
	if cfg.Width > MaxSide || cfg.Height > MaxSide || int64(cfg.Width)*int64(cfg.Height) > MaxPixels {
		return Image{}, fmt.Errorf("%w: %dx%d (max %d px per side, %d total)", ErrTooManyPixels, cfg.Width, cfg.Height, MaxSide, MaxPixels)
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return Image{}, ErrInvalidImage
	}
	var buf bytes.Buffer
	mime := "image/png"
	if format == "jpeg" {
		mime = "image/jpeg"
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 92}); err != nil {
			return Image{}, ErrInvalidImage
		}
	} else if err := png.Encode(&buf, img); err != nil {
		return Image{}, ErrInvalidImage
	}
	if buf.Len() > MaxInputBytes {
		return Image{}, fmt.Errorf("%w: normalized image is %d bytes (max %d)", ErrTooLarge, buf.Len(), MaxInputBytes)
	}
	sum := sha256.Sum256(buf.Bytes())
	return Image{
		Data:   buf.Bytes(),
		MIME:   mime,
		Width:  cfg.Width,
		Height: cfg.Height,
		SHA256: hex.EncodeToString(sum[:]),
	}, nil
}
