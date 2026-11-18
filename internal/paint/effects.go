package paint

import (
	"image"
	"math"

	"github.com/invopop/merino/internal/css"
	"github.com/invopop/merino/internal/layout"
	"github.com/invopop/merino/internal/pdf"
)

// Gradients and box shadows, drawn as the reference draws them: a
// gradient is an axial or radial shading clipped to the box, a sharp
// shadow a filled copy of the box's shape, and a blurred shadow a
// raster image with a soft mask, all kept out from under the box.

// shadowScale is the raster resolution of blurred shadows, in pixels
// per point.
const shadowScale = 2.0

// gradient paints the box's background gradient over its border box.
func (pt *Painter) gradient(f *layout.Fragment, g *css.Gradient) {
	w, h := f.W, f.H
	if w <= 0 || h <= 0 {
		return
	}
	var sh pdf.Shading
	var length float64
	if g.Radial {
		sh.Radial = true
		cx := f.X + g.Position[0].Resolve(w, w/2)
		cy := f.Y + g.Position[1].Resolve(h, h/2)
		rx, ry := radialSize(g, cx-f.X, cy-f.Y, w, h)
		if rx <= 0 || ry <= 0 {
			return
		}
		sh.X0, sh.Y0, sh.R, sh.ScaleY = cx, cy, rx, ry/rx
		length = rx
	} else {
		angle := g.Angle
		if g.Corner != [2]int{} {
			// The gradient runs to a corner: perpendicular to the other
			// diagonal (CSS Images §3.1.1).
			a := math.Atan2(w, h) * 180 / math.Pi
			switch g.Corner {
			case [2]int{1, -1}:
				angle = a
			case [2]int{1, 1}:
				angle = 180 - a
			case [2]int{-1, 1}:
				angle = 180 + a
			default:
				angle = 360 - a
			}
		}
		rad := angle * math.Pi / 180
		dx, dy := math.Sin(rad), -math.Cos(rad)
		length = math.Abs(w*dx) + math.Abs(h*dy)
		cx, cy := f.X+w/2, f.Y+h/2
		sh.X0, sh.Y0 = cx-dx*length/2, cy-dy*length/2
		sh.X1, sh.Y1 = cx+dx*length/2, cy+dy*length/2
	}
	sh.Stops = stopPositions(g.Stops, length)
	pt.page.FillShading(f.X, f.Y, w, h, clampRadius(f.Box.Style.Radius, w, h), sh)
}

// radialSize gives the ending shape's radii for a centre at (cx, cy)
// inside a w×h box.
func radialSize(g *css.Gradient, cx, cy, w, h float64) (rx, ry float64) {
	dl, dr, dt, db := cx, w-cx, cy, h-cy
	switch g.Size {
	case "closest-side":
		rx, ry = math.Min(dl, dr), math.Min(dt, db)
		if g.Circle {
			rx = math.Min(rx, ry)
			ry = rx
		}
	case "farthest-side":
		rx, ry = math.Max(dl, dr), math.Max(dt, db)
		if g.Circle {
			rx = math.Max(rx, ry)
			ry = rx
		}
	case "closest-corner":
		fx, fy := math.Min(dl, dr), math.Min(dt, db)
		rx, ry = cornerEllipse(g, fx, fy, w, h)
	default: // farthest-corner
		fx, fy := math.Max(dl, dr), math.Max(dt, db)
		rx, ry = cornerEllipse(g, fx, fy, w, h)
	}
	return rx, ry
}

// cornerEllipse is the shape through the corner at (fx, fy) from the
// centre: a circle, or an ellipse with the box's aspect ratio.
func cornerEllipse(g *css.Gradient, fx, fy, w, h float64) (rx, ry float64) {
	if g.Circle || h <= 0 || w <= 0 {
		r := math.Hypot(fx, fy)
		return r, r
	}
	ratio := w / h
	rx = math.Sqrt(fx*fx + fy*fy*ratio*ratio)
	return rx, rx / ratio
}

// stopPositions resolves the stops' positions to fractions of the
// gradient line: missing ones are spread evenly between their
// neighbours, and none goes back before the one before it (CSS Images
// §3.4.3).
func stopPositions(stops []css.GradientStop, length float64) []pdf.ShadingStop {
	out := make([]pdf.ShadingStop, len(stops))
	pos := make([]float64, len(stops))
	known := make([]bool, len(stops))
	for i, s := range stops {
		out[i].Color = pdf.Color{R: s.Color.R, G: s.Color.G, B: s.Color.B, A: s.Color.A}
		if s.HasPos {
			if s.Pos.K == css.Percent {
				pos[i] = s.Pos.V / 100
			} else if length > 0 {
				pos[i] = s.Pos.Resolve(length, 0) / length
			}
			known[i] = true
		}
	}
	if !known[0] {
		pos[0], known[0] = 0, true
	}
	if n := len(stops) - 1; !known[n] {
		pos[n], known[n] = 1, true
	}
	for i := 1; i < len(stops); i++ {
		if known[i] {
			continue
		}
		j := i + 1
		for !known[j] {
			j++
		}
		step := (pos[j] - pos[i-1]) / float64(j-i+1)
		for k := i; k < j; k++ {
			pos[k] = pos[k-1] + step
			known[k] = true
		}
	}
	for i := range pos {
		if i > 0 && pos[i] < pos[i-1] {
			pos[i] = pos[i-1]
		}
		out[i].T = pos[i]
	}
	return out
}

// grown gives the corner radii of the box's shape grown (or shrunk,
// for a negative amount) by d.
func grown(r [4]float64, d float64) [4]float64 {
	for k := range r {
		if r[k] > 0 {
			r[k] = math.Max(r[k]+d, 0)
		}
	}
	return r
}

// shadows paints the box's outer shadows behind it, the last listed
// first.
func (pt *Painter) shadows(f *layout.Fragment) {
	st := f.Box.Style
	if len(st.BoxShadow) == 0 || f.W <= 0 || f.H <= 0 {
		return
	}
	r := clampRadius(st.Radius, f.W, f.H)
	for i := len(st.BoxShadow) - 1; i >= 0; i-- {
		sh := st.BoxShadow[i]
		if sh.Inset || !sh.Color.Visible() {
			continue
		}
		x, y := f.X+sh.X-sh.Spread, f.Y+sh.Y-sh.Spread
		w, h := f.W+2*sh.Spread, f.H+2*sh.Spread
		if w <= 0 || h <= 0 {
			continue
		}
		sr := grown(r, sh.Spread)
		ext := 2 * sh.Blur
		pt.page.Save()
		pt.page.ClipOutsideRoundedRect(f.X, f.Y, f.W, f.H, r, math.Abs(sh.X)+math.Abs(sh.Y)+math.Abs(sh.Spread)+ext+1)
		if sh.Blur <= 0 {
			pt.page.FillRoundedRect(x, y, w, h, sr, col(sh.Color))
		} else if im := pt.blurredShadow(w, h, sr, sh, false); im != nil {
			pt.page.Image(im, x-ext, y-ext, w+2*ext, h+2*ext)
		}
		pt.page.Restore()
	}
}

// insetShadows paints the box's inset shadows inside its padding box,
// over its background, the last listed first.
func (pt *Painter) insetShadows(f *layout.Fragment) {
	st := f.Box.Style
	if len(st.BoxShadow) == 0 {
		return
	}
	// The padding box and its radii.
	bl, bt := st.BorderWidth(css.Left), st.BorderWidth(css.Top)
	px, py := f.X+bl, f.Y+bt
	pw, ph := f.W-bl-st.BorderWidth(css.Right), f.H-bt-st.BorderWidth(css.Bottom)
	if pw <= 0 || ph <= 0 {
		return
	}
	pr := grown(clampRadius(st.Radius, f.W, f.H), -math.Max(math.Max(bl, bt), 0))
	for i := len(st.BoxShadow) - 1; i >= 0; i-- {
		sh := st.BoxShadow[i]
		if !sh.Inset || !sh.Color.Visible() {
			continue
		}
		// The shadow fills the padding box outside the inner shape: the
		// padding box moved by the offsets and shrunk by the spread.
		ix, iy := px+sh.X+sh.Spread, py+sh.Y+sh.Spread
		iw, ih := pw-2*sh.Spread, ph-2*sh.Spread
		ir := grown(pr, -sh.Spread)
		pt.page.Save()
		pt.page.ClipRoundedRect(px, py, pw, ph, pr)
		switch {
		case iw <= 0 || ih <= 0:
			// The inner shape vanished: the shadow covers the box.
			pt.page.FillRect(px, py, pw, ph, col(sh.Color))
		case sh.Blur <= 0:
			pt.page.ClipOutsideRoundedRect(ix, iy, iw, ih, ir, math.Abs(sh.X)+math.Abs(sh.Y)+math.Abs(sh.Spread)+pw+ph)
			pt.page.FillRect(px, py, pw, ph, col(sh.Color))
		default:
			// A mask over the padding box (plus the blur's reach) that is
			// clear inside the inner shape, blurred.
			ext := 2 * sh.Blur
			inner := css.Shadow{X: ix - px, Y: iy - py, Blur: sh.Blur, Color: sh.Color}
			if im := pt.blurredShadowMask(pw, ph, iw, ih, ir, inner, true); im != nil {
				pt.page.Image(im, px-ext, py-ext, pw+2*ext, ph+2*ext)
			}
		}
		pt.page.Restore()
	}
}

// blurredShadow rasterises a w×h rounded rectangle, blurred with the
// shadow's radius, as an image in the shadow's colour whose soft mask
// is the blurred coverage. The image extends two blur radii beyond the
// rectangle on every side.
func (pt *Painter) blurredShadow(w, h float64, r [4]float64, sh css.Shadow, _ bool) *pdf.Image {
	return pt.blurredShadowMask(w, h, w, h, r, sh, false)
}

// blurredShadowMask rasterises the area of a w×h box (plus two blur
// radii around it) that lies inside (inset false) or outside (inset
// true) the iw×ih rounded rectangle at the shadow's offsets, blurred,
// as an image in the shadow's colour with the coverage as soft mask.
func (pt *Painter) blurredShadowMask(w, h, iw, ih float64, r [4]float64, sh css.Shadow, inset bool) *pdf.Image {
	ext := 2 * sh.Blur
	pw, ph := int(math.Ceil((w+2*ext)*shadowScale)), int(math.Ceil((h+2*ext)*shadowScale))
	if pw <= 0 || ph <= 0 || pw*ph > 4<<20 {
		return nil
	}
	mask := make([]float64, pw*ph)
	ox, oy := 0.0, 0.0
	if inset {
		ox, oy = sh.X, sh.Y
	}
	for py := 0; py < ph; py++ {
		for px := 0; px < pw; px++ {
			x := (float64(px)+0.5)/shadowScale - ext
			y := (float64(py)+0.5)/shadowScale - ext
			if insideRounded(x-ox, y-oy, iw, ih, r) != inset {
				mask[py*pw+px] = 1
			}
		}
	}
	// A Gaussian of standard deviation half the blur radius, as three
	// box blurs.
	sigma := sh.Blur / 2 * shadowScale
	boxR := int(math.Round(math.Sqrt(sigma*sigma*12/3+1)/2 - 0.5))
	if boxR < 1 {
		boxR = 1
	}
	tmp := make([]float64, pw*ph)
	for pass := 0; pass < 3; pass++ {
		boxBlurH(mask, tmp, pw, ph, boxR)
		boxBlurV(tmp, mask, pw, ph, boxR)
	}
	img := image.NewNRGBA(image.Rect(0, 0, pw, ph))
	cr, cg, cb := uint8(sh.Color.R*255+0.5), uint8(sh.Color.G*255+0.5), uint8(sh.Color.B*255+0.5)
	for i, m := range mask {
		img.Pix[i*4], img.Pix[i*4+1], img.Pix[i*4+2] = cr, cg, cb
		img.Pix[i*4+3] = uint8(math.Min(m*sh.Color.A*255+0.5, 255))
	}
	return pt.doc.AddGoImage(img)
}

// insideRounded reports whether (x, y) lies inside the w×h rounded
// rectangle at the origin.
func insideRounded(x, y, w, h float64, r [4]float64) bool {
	if x < 0 || y < 0 || x > w || y > h {
		return false
	}
	// Corner circles: top-left, top-right, bottom-right, bottom-left.
	check := func(cx, cy, rad float64) bool {
		return rad <= 0 || math.Hypot(x-cx, y-cy) <= rad
	}
	switch {
	case x < r[0] && y < r[0]:
		return check(r[0], r[0], r[0])
	case x > w-r[1] && y < r[1]:
		return check(w-r[1], r[1], r[1])
	case x > w-r[2] && y > h-r[2]:
		return check(w-r[2], h-r[2], r[2])
	case x < r[3] && y > h-r[3]:
		return check(r[3], h-r[3], r[3])
	}
	return true
}

// boxBlurH averages each row over a window of 2r+1 pixels into dst.
func boxBlurH(src, dst []float64, w, h, r int) {
	for y := 0; y < h; y++ {
		row := src[y*w : (y+1)*w]
		out := dst[y*w : (y+1)*w]
		sum := 0.0
		for x := -r; x <= r; x++ {
			if x >= 0 && x < w {
				sum += row[x]
			}
		}
		for x := 0; x < w; x++ {
			out[x] = sum / float64(2*r+1)
			if x-r >= 0 {
				sum -= row[x-r]
			}
			if x+r+1 < w {
				sum += row[x+r+1]
			}
		}
	}
}

// boxBlurV averages each column over a window of 2r+1 pixels into dst.
func boxBlurV(src, dst []float64, w, h, r int) {
	for x := 0; x < w; x++ {
		sum := 0.0
		for y := -r; y <= r; y++ {
			if y >= 0 && y < h {
				sum += src[y*w+x]
			}
		}
		for y := 0; y < h; y++ {
			dst[y*w+x] = sum / float64(2*r+1)
			if y-r >= 0 {
				sum -= src[(y-r)*w+x]
			}
			if y+r+1 < h {
				sum += src[(y+r+1)*w+x]
			}
		}
	}
}
