package hubcore

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"sync"
	"time"
)

// The picture Telegram, Google and other apps show beside a link to the
// site (og:image): the same map as the home page, drawn as a 1200×630 PNG
// from the live server list. It changes only when the servers do.

var siteOG struct {
	sync.Mutex
	key string
	png []byte
	at  time.Time
}

func (s *Store) siteOGImage(ctx context.Context) []byte {
	st := s.StatusFor(ctx, "", 0)
	var key strings.Builder
	for _, sv := range st.Servers {
		key.WriteString(sv.ID + "\x00" + sv.Flag + "\x00")
	}
	siteOG.Lock()
	defer siteOG.Unlock()
	if siteOG.png != nil && siteOG.key == key.String() && time.Since(siteOG.at) < 6*time.Hour {
		return siteOG.png
	}
	b := drawSiteOG(st.Servers)
	if b != nil {
		siteOG.key, siteOG.png, siteOG.at = key.String(), b, time.Now()
	}
	return b
}

var (
	ogVoid = color.NRGBA{5, 7, 11, 255}
	ogGrid = color.NRGBA{26, 37, 49, 255}
	ogLit  = color.NRGBA{30, 100, 82, 255}
	ogHome = color.NRGBA{36, 184, 127, 255}
	ogMint = color.NRGBA{40, 247, 160, 255}
)

func drawSiteOG(servers []StatusServer) []byte {
	const W, H = 1200, 630
	L := newSiteLayout(servers, "en", 90, float64(W)/H, 520)
	if L == nil {
		return nil
	}
	img := image.NewRGBA(image.Rect(0, 0, W, H))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = ogVoid.R, ogVoid.G, ogVoid.B, 255
	}
	k := W / L.w // pixels per map unit
	px := func(x, y float64) (float64, float64) { return (x - L.minX) * k, (y - L.minY) * k }
	// Land, the countries with servers, and Iran.
	r := L.m.Step * 0.27 * k
	for code, pts := range L.m.Dots {
		c := ogGrid
		switch {
		case code == "IR":
			c = ogHome
		case L.served[code]:
			c = ogLit
		}
		for i := 0; i+1 < len(pts); i += 2 {
			x, y := px(float64(pts[i])/10, float64(pts[i+1])/10)
			if x < -r || y < -r || x > W+r || y > H+r {
				continue
			}
			ogDisc(img, x, y, r, c, 1)
		}
	}
	// Routes from Iran.
	hx, hy := px(L.hx, L.hy)
	for _, n := range L.nodes {
		x1, y1 := px(n.x, n.y)
		mx, my := (hx+x1)/2, (hy+y1)/2
		dx, dy := x1-hx, y1-hy
		l := math.Hypot(dx, dy)
		if l == 0 {
			continue
		}
		nx, ny := dy/l, -dx/l
		if ny > 0 {
			nx, ny = -nx, -ny
		}
		cx, cy := mx+nx*0.22*l, my+ny*0.22*l
		steps := int(l / 2.5)
		for i := 0; i <= steps; i++ {
			t := float64(i) / float64(steps)
			x := (1-t)*(1-t)*hx + 2*(1-t)*t*cx + t*t*x1
			y := (1-t)*(1-t)*hy + 2*(1-t)*t*cy + t*t*y1
			ogDisc(img, x, y, 1.3, ogMint, 0.45)
		}
	}
	for _, n := range L.nodes {
		x, y := px(n.x, n.y)
		ogDisc(img, x, y, 15, ogMint, 0.16)
		ogDisc(img, x, y, 6.5, ogMint, 1)
	}
	ogDisc(img, hx, hy, 24, ogMint, 0.12)
	ogRing(img, hx, hy, 24, 1.8, ogMint)
	ogDisc(img, hx, hy, 9, ogMint, 1)
	var b bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&b, img); err != nil {
		return nil
	}
	return b.Bytes()
}

// ogDisc paints a smooth-edged disc at opacity a.
func ogDisc(img *image.RGBA, cx, cy, r float64, c color.NRGBA, a float64) {
	ogPaint(img, cx, cy, r+1, func(d float64) float64 { return math.Max(0, math.Min(1, r+0.5-d)) * a }, c)
}

// ogRing paints a circle's outline of width w.
func ogRing(img *image.RGBA, cx, cy, r, w float64, c color.NRGBA) {
	ogPaint(img, cx, cy, r+w+1, func(d float64) float64 { return math.Max(0, math.Min(1, w/2+0.5-math.Abs(d-r))) }, c)
}

func ogPaint(img *image.RGBA, cx, cy, reach float64, cover func(d float64) float64, c color.NRGBA) {
	b := img.Bounds()
	x0, x1 := max(b.Min.X, int(cx-reach)), min(b.Max.X-1, int(cx+reach))
	y0, y1 := max(b.Min.Y, int(cy-reach)), min(b.Max.Y-1, int(cy+reach))
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			a := cover(math.Hypot(float64(x)+0.5-cx, float64(y)+0.5-cy))
			if a <= 0 {
				continue
			}
			i := img.PixOffset(x, y)
			p := img.Pix[i : i+3 : i+3]
			p[0] = uint8(float64(p[0])*(1-a) + float64(c.R)*a)
			p[1] = uint8(float64(p[1])*(1-a) + float64(c.G)*a)
			p[2] = uint8(float64(p[2])*(1-a) + float64(c.B)*a)
		}
	}
}
