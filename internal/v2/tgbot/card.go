package tgbot

import (
	"bytes"
	"context"
	"embed"
	"fmt"
	"image"
	"image/draw"
	"image/jpeg"
	"image/png"
	"math"
	"strconv"
	"strings"
	"sync"

	"github.com/darktunnelmika/dark-xray-pro/internal/v2/hubcore"
)

// The hub's own bot (the "signature" theme) opens its menu under a card
// drawn for that customer: the volume left as a ring with its number, the
// days left and the state of the service. The words and digits are small
// pictures made ahead (card/), so nothing here has to shape Persian text;
// the ring is drawn point by point. A card is uploaded once and then sent
// again by its file id while its numbers stay the same.

//go:embed card/*
var cardFS embed.FS

var (
	cardOnce sync.Once
	cardBG   image.Image
	cardSp   = map[string]image.Image{}
	cardIDs  sync.Map // a card's key → Telegram's file id
	cardN    int
	cardMu   sync.Mutex
)

func cardLoad() {
	files, _ := cardFS.ReadDir("card")
	for _, f := range files {
		raw, err := cardFS.ReadFile("card/" + f.Name())
		if err != nil {
			continue
		}
		name, ext, _ := strings.Cut(f.Name(), ".")
		if ext == "jpg" {
			if img, err := jpeg.Decode(bytes.NewReader(raw)); err == nil && name == "bg" {
				cardBG = img
			}
			continue
		}
		if img, err := png.Decode(bytes.NewReader(raw)); err == nil {
			cardSp[name] = img
		}
	}
}

// cardData is what one card shows.
type cardData struct {
	Share    float64 // the volume left, 0..1
	Num      string  // its number in Persian digits ("∞" = unlimited)
	Unit     string  // the words under it (a picture's name: ugig, umeg, ...)
	Days     string  // the days left in Persian digits ("" = none to show)
	DayWord  string  // wday after the digits, or wnoend / wdone alone
	DayShare float64 // the thin ring, 0..1
	Pill     string  // pon, pact, pnew, pend, poff
}

func (d cardData) key() string {
	return fmt.Sprintf("%d|%s|%s|%s|%s|%d|%s", int(d.Share*200+0.5), d.Num, d.Unit, d.Days, d.DayWord, int(d.DayShare*60+0.5), d.Pill)
}

// cardOf sums a customer's services into one card (as the menu's summary
// does): what is left in the live ones, and the nearest end.
func cardOf(views []hubcore.ClientView, now int64) cardData {
	var left, total int64
	live, unl, online, fresh, off := 0, false, false, false, 0
	soon, first := int64(-1), int64(0)
	for _, c := range views {
		if !c.Enabled {
			off++
			continue
		}
		if c.Remaining == 0 || (c.EffectiveUntil > 0 && c.EffectiveUntil <= now) {
			continue
		}
		live++
		online = online || c.Online
		switch {
		case c.VolumeBytes < 0:
			unl = true
		case c.VolumeBytes > 0:
			total += c.VolumeBytes
			left += max(c.VolumeBytes-c.Usage.Up-c.Usage.Down, 0)
		}
		if c.EffectiveUntil > now {
			if d := (c.EffectiveUntil - now + 86399) / 86400; soon < 0 || d < soon {
				soon = d
			}
		} else if c.EffectiveUntil == 0 && c.DurationSeconds >= 86400 && c.Usage.FirstSeen == 0 {
			fresh = true
			first = c.DurationSeconds / 86400
		}
	}
	if live == 0 {
		d := cardData{Num: "۰", Unit: "uend", DayWord: "wdone", Pill: "pend"}
		if off > 0 && off == len(views) {
			d.Pill = "poff"
		}
		return d
	}
	d := cardData{Share: 1, Num: "∞", Unit: "uunl", DayWord: "wnoend", DayShare: 1, Pill: "pact"}
	if !unl {
		d.Share = 0
		if total > 0 {
			d.Share = float64(left) / float64(total)
		}
		switch {
		case left >= 1<<30:
			v := float64(left) / (1 << 30)
			prec := 1
			if v >= 100 {
				prec = 0
			}
			d.Num, d.Unit = strings.TrimSuffix(strconv.FormatFloat(v, 'f', prec, 64), ".0"), "ugig"
		case left >= 1<<20:
			d.Num, d.Unit = strconv.FormatInt(left>>20, 10), "umeg"
		default:
			d.Num, d.Unit = strconv.FormatInt(left>>10, 10), "ukb"
		}
		d.Num = strings.ReplaceAll(faNum(d.Num), ".", "٫")
	}
	switch {
	case soon >= 0:
		d.Days, d.DayWord, d.DayShare = faNum(strconv.FormatInt(soon, 10)), "wday", math.Min(1, float64(soon)/30)
	case fresh:
		d.Days, d.DayWord = faNum(strconv.FormatInt(first, 10)), "wday"
	}
	switch {
	case online:
		d.Pill = "pon"
	case fresh && soon < 0:
		d.Pill = "pnew"
	}
	return d
}

// cardGlyphs are the pictures of a number in one size (b, m or s) and their
// width side by side.
func cardGlyphs(set, num string) ([]image.Image, int) {
	var out []image.Image
	w := 0
	for _, r := range num {
		name := ""
		switch {
		case r >= '۰' && r <= '۹':
			name = set + string(rune('0'+r-'۰'))
		case r == '٫':
			name = set + "dot"
		case r == '∞':
			name = set + "inf"
		}
		if g := cardSp[name]; g != nil {
			out = append(out, g)
			w += g.Bounds().Dx()
		}
	}
	return out, w
}

func cardPut(dst *image.RGBA, src image.Image, x, y int) {
	if src == nil {
		return
	}
	b := src.Bounds()
	draw.Draw(dst, image.Rect(x, y, x+b.Dx(), y+b.Dy()), src, b.Min, draw.Over)
}

// cardArc draws part of a ring from the top, clockwise, with round ends;
// col gives the colour along it (0..1).
func cardArc(img *image.RGBA, cx, cy, r, w, part, alpha float64, col func(t float64) [3]float64) {
	if part <= 0 {
		return
	}
	part = math.Min(1, math.Max(part, 0.012))
	end := part * 2 * math.Pi
	ex, ey := cx+r*math.Sin(end), cy-r*math.Cos(end)
	sx, sy := cx, cy-r
	h := w / 2
	for y := int(cy - r - h - 1); y <= int(cy+r+h+1); y++ {
		for x := int(cx - r - h - 1); x <= int(cx+r+h+1); x++ {
			if !image.Pt(x, y).In(img.Rect) {
				continue
			}
			dx, dy := float64(x)+0.5-cx, float64(y)+0.5-cy
			d := math.Hypot(dx, dy)
			if math.Abs(d-r) > h+1 {
				continue
			}
			ang := math.Atan2(dx, -dy)
			if ang < 0 {
				ang += 2 * math.Pi
			}
			cov, t := h+0.5-math.Abs(d-r), ang/(2*math.Pi)
			if part < 1 && ang > end {
				de, ds := math.Hypot(float64(x)+0.5-ex, float64(y)+0.5-ey), math.Hypot(float64(x)+0.5-sx, float64(y)+0.5-sy)
				t = part
				if ds < de {
					de, t = ds, 0
				}
				cov = h + 0.5 - de
			}
			a := math.Min(1, math.Max(0, cov)) * alpha
			if a <= 0 {
				continue
			}
			c := col(t)
			i := img.PixOffset(x, y)
			for k := 0; k < 3; k++ {
				img.Pix[i+k] = uint8(c[k]*a + float64(img.Pix[i+k])*(1-a) + 0.5)
			}
		}
	}
}

// drawCard is the card as a JPEG (nil when its pictures are missing).
func drawCard(d cardData) []byte {
	cardOnce.Do(cardLoad)
	if cardBG == nil {
		return nil
	}
	img := image.NewRGBA(cardBG.Bounds())
	draw.Draw(img, img.Rect, cardBG, cardBG.Bounds().Min, draw.Src)
	const cx, cy = 250.0, 262.0
	white := func(float64) [3]float64 { return [3]float64{255, 255, 255} }
	cardArc(img, cx, cy, 168, 24, 1, 0.09, white)
	cardArc(img, cx, cy, 168, 24, d.Share, 1, func(t float64) [3]float64 {
		return [3]float64{255, 43 + (122-43)*t, 68 + (60-68)*t} // #ff2b44 → #ff7a3c
	})
	cardArc(img, cx, cy, 136, 5, 1, 0.08, white)
	cardArc(img, cx, cy, 136, 5, d.DayShare, 0.85, white)

	// The number in the ring, in the size that fits, and its words under it.
	set := "b"
	gs, w := cardGlyphs(set, d.Num)
	if w > 215 {
		set = "m"
		gs, w = cardGlyphs(set, d.Num)
	}
	if len(gs) > 0 {
		hgt := gs[0].Bounds().Dy()
		x, top := int(cx)-w/2, int(cy)-hgt/2-18
		for _, g := range gs {
			cardPut(img, g, x, top)
			x += g.Bounds().Dx()
		}
		if u := cardSp[d.Unit]; u != nil {
			cardPut(img, u, int(cx)-u.Bounds().Dx()/2, top+hgt-8)
		}
	}

	// The right column, from its right edge: the days, then the state.
	const right = 940
	word := cardSp[d.DayWord]
	if d.Days != "" {
		gs, w := cardGlyphs("s", d.Days)
		x := right - w
		for _, g := range gs {
			cardPut(img, g, x, 196)
			x += g.Bounds().Dx()
		}
		if word != nil {
			cardPut(img, word, right-w-14-word.Bounds().Dx(), 196+(115-word.Bounds().Dy())/2+4)
		}
	} else if word != nil {
		cardPut(img, word, right-word.Bounds().Dx(), 226)
	}
	if p := cardSp[d.Pill]; p != nil {
		cardPut(img, p, right-p.Bounds().Dx(), 402)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 88}); err != nil {
		return nil
	}
	return buf.Bytes()
}

// hubCard reports whether this bot opens its menu under the card: the
// hub's own bot in the hub's own theme.
func (b *Bot) hubCard(ctx context.Context) bool {
	return b.Seller == "" && b.Store.Setting(ctx, "theme:") == hubcore.HubTheme
}

// sendCard sends the menu under this customer's card and reports whether
// it did (false: the caller sends the menu its usual way).
func (b *Bot) sendCard(ctx context.Context, chat int64, text string, kb *Keyboard) bool {
	up, ok := b.API.(photoUploader)
	if !ok {
		return false
	}
	emails, _ := b.clients(ctx, chat)
	var views []hubcore.ClientView
	for _, e := range emails {
		if c, err := b.Store.ClientByEmail(ctx, e); err == nil {
			views = append(views, c)
		}
	}
	if len(views) == 0 {
		return false // nothing to draw yet: the usual welcome
	}
	d := cardOf(views, b.now().Unix())
	key := d.key()
	if id, ok := cardIDs.Load(key); ok {
		err := b.API.SendPhotoID(ctx, chat, id.(string), text, kb)
		if err == nil || isBlocked(err) {
			return true
		}
		cardIDs.Delete(key) // the id went stale: draw and upload again
	}
	img := drawCard(d)
	if img == nil {
		return false
	}
	id, err := up.UploadPhoto(ctx, chat, "dark-card.jpg", img, text, kb)
	if err != nil {
		b.logf("tgbot card: %v", err)
		return false
	}
	if id != "" {
		cardMu.Lock()
		if cardN++; cardN > 4000 { // start over instead of growing without end
			cardN = 0
			cardIDs.Range(func(k, _ any) bool { cardIDs.Delete(k); return true })
		}
		cardMu.Unlock()
		cardIDs.Store(key, id)
	}
	return true
}
