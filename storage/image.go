package storage

import (
	"bytes"
	"image"
	"image/color"
	_ "image/jpeg"
	"image/png"
)

func decodeImage(b []byte, limit int) (image.Image, error) {
	config, format, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil || format != "jpeg" && format != "png" || config.Width <= 0 || config.Height <= 0 {
		return nil, ErrType
	}
	if config.Width > 16384 || config.Height > 16384 || config.Width > limit/config.Height {
		return nil, ErrPixels
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil || img.Bounds().Dx() != config.Width || img.Bounds().Dy() != config.Height {
		return nil, ErrType
	}
	return img, nil
}

// Thumbnail re-encodes a JPEG or PNG as a PNG, without metadata or upscaling.
// It averages premultiplied colors over each source region to preserve alpha.
func Thumbnail(data []byte, edge int) ([]byte, error) {
	if len(data) > maxBytes || edge < 1 || edge > 2048 {
		return nil, ErrTooLarge
	}
	src, err := decodeImage(data, maxPixels)
	if err != nil {
		return nil, err
	}
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	longest := max(w, h, edge)
	width, height := max(1, w*edge/longest), max(1, h*edge/longest)
	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			var r, g, b, a, n uint64
			for j := y * h / height; j < (y+1)*h/height; j++ {
				for i := x * w / width; i < (x+1)*w/width; i++ {
					rr, gg, bb, aa := src.At(i, j).RGBA()
					r += uint64(rr)
					g += uint64(gg)
					b += uint64(bb)
					a += uint64(aa)
					n++
				}
			}
			avg := func(sum uint64) uint8 { return uint8((sum / n) >> 8) }
			dst.SetRGBA(x, y, color.RGBA{R: avg(r), G: avg(g), B: avg(b), A: avg(a)})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, dst); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
