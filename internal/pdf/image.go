package pdf

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	_ "image/gif" // decoders for image sources
	"image/jpeg"
	_ "image/png" // decoders for image sources

	_ "golang.org/x/image/bmp"  // decoders for image sources
	_ "golang.org/x/image/tiff" // decoders for image sources
	_ "golang.org/x/image/webp" // decoders for image sources
)

// Image is a raster image resource.
type Image struct {
	index int
	obj   int
	W, H  int
	jpeg  []byte // passthrough DCT data
	rgb   []byte // raw 8-bit RGB samples
	alpha []byte // optional 8-bit soft mask
	smask int
	gray  bool // jpeg has a single component
}

// AddImage decodes JPEG, PNG or GIF bytes into an image resource. JPEG
// data is embedded as is.
func (d *Document) AddImage(data []byte) (*Image, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	im := &Image{index: len(d.images) + 1, W: cfg.Width, H: cfg.Height}
	if format == "jpeg" {
		// RGB (YCbCr) and gray JPEGs pass through; CMYK ones are decoded
		// and stored as RGB, since the document's colour space is sRGB.
		gray := cfg.ColorModel == color.GrayModel
		if gray || cfg.ColorModel == color.YCbCrModel {
			if _, err := jpeg.Decode(bytes.NewReader(data)); err == nil {
				im.jpeg, im.gray = data, gray
				d.addImage(im)
				return im, nil
			}
		}
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	d.fromImage(im, img)
	d.addImage(im)
	return im, nil
}

// AddGoImage adds an already decoded image.
func (d *Document) AddGoImage(img image.Image) *Image {
	b := img.Bounds()
	im := &Image{index: len(d.images) + 1, W: b.Dx(), H: b.Dy()}
	d.fromImage(im, img)
	d.addImage(im)
	return im
}

// addImage registers the image and, when the document is streaming,
// writes it out at once so its samples can be dropped.
func (d *Document) addImage(im *Image) {
	d.images = append(d.images, im)
	if d.out != nil {
		d.writeImage(im)
		im.jpeg, im.rgb, im.alpha = nil, nil, nil
	}
}

func (d *Document) fromImage(im *Image, img image.Image) {
	b := img.Bounds()
	rgba := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(rgba, rgba.Bounds(), img, b.Min, draw.Src)
	n := b.Dx() * b.Dy()
	im.rgb = make([]byte, 0, n*3)
	hasAlpha := false
	alpha := make([]byte, 0, n)
	for i := 0; i < n; i++ {
		px := rgba.Pix[i*4 : i*4+4]
		im.rgb = append(im.rgb, px[0], px[1], px[2])
		alpha = append(alpha, px[3])
		if px[3] != 255 {
			hasAlpha = true
		}
	}
	if hasAlpha {
		im.alpha = alpha
	}
}

func (d *Document) writeImage(im *Image) {
	im.obj = d.alloc()
	dict := map[string]string{
		"/Type": "/XObject", "/Subtype": "/Image",
		"/Width": fmt.Sprint(im.W), "/Height": fmt.Sprint(im.H),
		"/ColorSpace": "/DeviceRGB", "/BitsPerComponent": "8",
	}
	if im.jpeg != nil {
		dict["/Filter"] = "/DCTDecode"
		if im.gray {
			dict["/ColorSpace"] = "/DeviceGray"
		}
		d.set(im.obj, d.stream(dict, im.jpeg, false))
		return
	}
	if im.alpha != nil {
		im.smask = d.alloc()
		d.set(im.smask, d.stream(map[string]string{
			"/Type": "/XObject", "/Subtype": "/Image",
			"/Width": fmt.Sprint(im.W), "/Height": fmt.Sprint(im.H),
			"/ColorSpace": "/DeviceGray", "/BitsPerComponent": "8",
		}, im.alpha, true))
		dict["/SMask"] = fmt.Sprintf("%d 0 R", im.smask)
	}
	d.set(im.obj, d.stream(dict, im.rgb, true))
}
