package artwork

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif" // Decodes the few covers in this format.
	"image/jpeg"
	_ "image/png" // Decodes PNG covers.

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // Decodes WebP covers.
)

const (
	// maxPictureBytes and maxPixels stop files that would fill the memory. A small file can claim
	// to hold a huge picture. Scans of covers rarely have more than 9 million pixels.
	maxPictureBytes = 30 << 20
	maxPixels       = 25_000_000
	jpegQuality     = 85
)

// resize returns a picture as a JPEG that is at most size pixels wide and high. Transparent parts
// become white.
func resize(original []byte, size int) ([]byte, error) {
	if len(original) > maxPictureBytes {
		return nil, fmt.Errorf("the picture has %d bytes, which is too many", len(original))
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(original))
	if err != nil {
		return nil, err
	}
	if config.Width <= 0 || config.Height <= 0 {
		return nil, errors.New("the picture is empty")
	}
	if int64(config.Width)*int64(config.Height) > maxPixels {
		return nil, fmt.Errorf("the picture has %d x %d pixels, which is too many", config.Width, config.Height)
	}
	src, _, err := image.Decode(bytes.NewReader(original))
	if err != nil {
		return nil, err
	}
	width, height := fit(src.Bounds().Dx(), src.Bounds().Dy(), size)
	dst := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(dst, dst.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.CatmullRom.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Over, nil)
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: jpegQuality}); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// fit shrinks a rectangle to size, keeping its shape.
func fit(width, height, size int) (int, int) {
	longer := max(width, height)
	if longer <= size {
		return width, height
	}
	return max(1, width*size/longer), max(1, height*size/longer)
}
