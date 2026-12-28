package main

// Small JPEG pictures for the grid view, so a folder of photos doesn't send
// every photo at full size to the browser. JPEG, PNG and GIF only.

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"strconv"
	"sync"
)

const (
	thumbSize      = 192
	thumbMaxPixels = 80_000_000 // larger pictures would need too much memory
	thumbCacheMax  = 800
)

type thumbCache struct {
	mu    sync.Mutex
	items map[string][]byte
	order []string
}

var thumbs = &thumbCache{items: map[string][]byte{}}

// thumbSlots keeps a folder of big photos from using every core and much
// memory at once.
var thumbSlots = make(chan struct{}, 2)

func (c *thumbCache) get(key string) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.items[key]
}

func (c *thumbCache) put(key string, b []byte) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.items[key]; ok {
		return
	}
	c.items[key] = b
	c.order = append(c.order, key)
	if len(c.order) > thumbCacheMax {
		delete(c.items, c.order[0])
		c.order = c.order[1:]
	}
}

// exifOrientation reads the "which way up" tag cameras and phones write
// instead of turning the picture. 1 means as stored.
func exifOrientation(head []byte) int {
	if len(head) < 4 || head[0] != 0xFF || head[1] != 0xD8 {
		return 1
	}
	for i := 2; i+4 <= len(head) && head[i] == 0xFF; {
		marker := head[i+1]
		n := int(binary.BigEndian.Uint16(head[i+2:]))
		if n < 2 || marker == 0xDA {
			return 1
		}
		if marker == 0xE1 && i+10 <= len(head) && string(head[i+4:i+10]) == "Exif\x00\x00" {
			t := head[i+10 : min(i+2+n, len(head))]
			if len(t) < 8 {
				return 1
			}
			var bo binary.ByteOrder = binary.BigEndian
			if t[0] == 'I' {
				bo = binary.LittleEndian
			}
			at := int(bo.Uint32(t[4:]))
			if at < 8 || at+2 > len(t) {
				return 1
			}
			for k, count := 0, int(bo.Uint16(t[at:])); k < count; k++ {
				e := at + 2 + k*12
				if e+12 > len(t) {
					break
				}
				if bo.Uint16(t[e:]) == 0x0112 {
					if o := int(bo.Uint16(t[e+8:])); o >= 1 && o <= 8 {
						return o
					}
					return 1
				}
			}
			return 1
		}
		i += 2 + n
	}
	return 1
}

// shrink scales src to fit a square of side max, averaging a few points of
// each source block, and applies the orientation.
func shrink(src image.Image, max, orientation int) *image.RGBA {
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	scale := 1.0
	if w > max || h > max {
		scale = float64(max) / float64(w)
		if h > w {
			scale = float64(max) / float64(h)
		}
	}
	tw, th := int(float64(w)*scale+0.5), int(float64(h)*scale+0.5)
	if tw < 1 {
		tw = 1
	}
	if th < 1 {
		th = 1
	}
	ow, oh := tw, th
	if orientation >= 5 {
		ow, oh = th, tw
	}
	out := image.NewRGBA(image.Rect(0, 0, ow, oh))
	const samples = 4
	for y := 0; y < th; y++ {
		for x := 0; x < tw; x++ {
			var r, g, bl uint32
			for sy := 0; sy < samples; sy++ {
				for sx := 0; sx < samples; sx++ {
					px := b.Min.X + (x*samples+sx)*w/(tw*samples)
					py := b.Min.Y + (y*samples+sy)*h/(th*samples)
					cr, cg, cb, ca := src.At(px, py).RGBA()
					// Transparent parts show on white.
					r += cr + (0xffff - ca)
					g += cg + (0xffff - ca)
					bl += cb + (0xffff - ca)
				}
			}
			n := uint32(samples * samples * 257)
			dx, dy := x, y
			switch orientation {
			case 2:
				dx = tw - 1 - x
			case 3:
				dx, dy = tw-1-x, th-1-y
			case 4:
				dy = th - 1 - y
			case 5:
				dx, dy = y, x
			case 6:
				dx, dy = th-1-y, x
			case 7:
				dx, dy = th-1-y, tw-1-x
			case 8:
				dx, dy = y, tw-1-x
			}
			out.SetRGBA(dx, dy, color.RGBA{uint8(r / n), uint8(g / n), uint8(bl / n), 255})
		}
	}
	return out
}

func makeThumb(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, newError(404, "%s can't be read.", path)
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > thumbMaxPixels {
		return nil, newError(415, "No thumbnail for %s.", path)
	}
	head := make([]byte, 128<<10)
	n, _ := f.ReadAt(head, 0)
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	img, _, err := image.Decode(f)
	if err != nil {
		return nil, newError(415, "No thumbnail for %s.", path)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, shrink(img, thumbSize, exifOrientation(head[:n])), &jpeg.Options{Quality: 78}); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func handleThumb(w http.ResponseWriter, r *http.Request) {
	p, err := resolvePath(queryParam(r, "path"))
	if err != nil {
		handleErr(w, err)
		return
	}
	info, err := os.Stat(p)
	if err != nil || !info.Mode().IsRegular() {
		writeError(w, 404, p+" is not a file.")
		return
	}
	key := p + "\x00" + strconv.FormatInt(info.ModTime().UnixNano(), 10) + "\x00" + strconv.FormatInt(info.Size(), 10)
	b := thumbs.get(key)
	if b == nil {
		select {
		case thumbSlots <- struct{}{}:
		case <-r.Context().Done():
			return
		}
		b, err = makeThumb(p)
		<-thumbSlots
		if err != nil {
			handleErr(w, err)
			return
		}
		thumbs.put(key, b)
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Content-Length", strconv.Itoa(len(b)))
	w.Write(b)
}
