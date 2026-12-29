// Package qr finds QR codes in pictures: a screenshot, an image file or a pasted image.
package qr

import (
	"bytes"
	"errors"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"

	"github.com/makiuchi-d/gozxing"
	multiqr "github.com/makiuchi-d/gozxing/multi/qrcode"
	"github.com/makiuchi-d/gozxing/qrcode"
)

// ErrNone means the picture has no QR code that could be read.
var ErrNone = errors.New("图片里没有找到二维码")

// Decode returns the text of every QR code in img (several on one screen are fine).
func Decode(img image.Image) ([]string, error) {
	bmp, err := gozxing.NewBinaryBitmapFromImage(img)
	if err != nil {
		return nil, ErrNone
	}
	hints := map[gozxing.DecodeHintType]interface{}{gozxing.DecodeHintType_TRY_HARDER: true}
	var out []string
	if rs, err := multiqr.NewQRCodeMultiReader().DecodeMultiple(bmp, hints); err == nil {
		for _, r := range rs {
			out = append(out, r.GetText())
		}
	}
	if len(out) == 0 {
		if r, err := qrcode.NewQRCodeReader().Decode(bmp, hints); err == nil {
			out = append(out, r.GetText())
		}
	}
	if len(out) == 0 {
		return nil, ErrNone
	}
	return out, nil
}

// DecodeBytes reads a PNG, JPEG or GIF file's bytes.
func DecodeBytes(b []byte) ([]string, error) {
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, errors.New("不是能识别的图片（支持 PNG、JPG、GIF）")
	}
	return Decode(img)
}
