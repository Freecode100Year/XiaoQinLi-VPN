package qr

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"testing"

	"github.com/makiuchi-d/gozxing"
	"github.com/makiuchi-d/gozxing/qrcode"
)

func code(t *testing.T, text string, size int) image.Image {
	m, err := qrcode.NewQRCodeWriter().Encode(text, gozxing.BarcodeFormat_QR_CODE, size, size, nil)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestDecode(t *testing.T) {
	link := "vless://2b7e3a1c-9d4f-4e5a-8b6c-0123456789ab@1.2.3.4:443?security=reality&sni=www.microsoft.com#东京"
	// Two codes on a big "screen", away from the corner.
	screen := image.NewRGBA(image.Rect(0, 0, 1600, 900))
	draw.Draw(screen, screen.Bounds(), &image.Uniform{color.RGBA{230, 230, 240, 255}}, image.Point{}, draw.Src)
	draw.Draw(screen, image.Rect(300, 200, 600, 500), code(t, link, 300), image.Point{}, draw.Src)
	draw.Draw(screen, image.Rect(1000, 300, 1300, 600), code(t, "trojan://p@example.com:443#b", 300), image.Point{}, draw.Src)
	var buf bytes.Buffer
	if err := png.Encode(&buf, screen); err != nil {
		t.Fatal(err)
	}
	got, err := DecodeBytes(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, g := range got {
		found[g] = true
	}
	if !found[link] || !found["trojan://p@example.com:443#b"] {
		t.Fatalf("got %q", got)
	}
	if _, err := Decode(image.NewGray(image.Rect(0, 0, 200, 200))); err != ErrNone {
		t.Fatalf("blank picture: %v", err)
	}
	if _, err := DecodeBytes([]byte("not a picture")); err == nil {
		t.Fatal("garbage accepted")
	}
}
