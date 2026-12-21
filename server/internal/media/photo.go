package media

import (
	"bufio"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"io"
	"time"

	"golang.org/x/image/webp"
)

// Pictures larger than this are refused before any memory is set aside for them. Decoding
// takes 1.5-3 bytes a pixel for an ordinary JPEG, and up to 15 for the other kinds.
const (
	maxPixelsJPEG  = 110_000_000 // the 108 MP mode of phones
	maxPixelsOther = 25_000_000
	decodeTime     = 20 * time.Second
)

var errLarge = Refused("the photo has too many pixels")

// photo decodes a picture and returns it upright, on white, with its longest side at most side.
func photo(r io.ReadSeeker, size int64, k kind, side int) (*image.RGBA, error) {
	if size > MaxPhoto {
		return nil, Refused("the photo file is too large (60 MB at most)")
	}
	turn, limit := 1, maxPixelsOther
	var config func(io.Reader) (image.Config, error)
	var decode func(io.Reader) (image.Image, error)
	switch k {
	case jpegPhoto:
		config, decode = jpeg.DecodeConfig, jpeg.Decode
		var baseline bool
		turn, baseline = scanJPEG(bufio.NewReader(r))
		if baseline {
			limit = maxPixelsJPEG
		}
	case pngPhoto:
		config, decode = png.DecodeConfig, png.Decode
	case webpPhoto:
		config, decode = webp.DecodeConfig, webp.Decode
		turn = scanWebP(r)
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	c, err := config(bufio.NewReader(r))
	if err != nil || c.Width <= 0 || c.Height <= 0 {
		return nil, errDamaged
	}
	if int64(c.Width)*int64(c.Height) > int64(limit) {
		return nil, errLarge
	}
	if _, err := r.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	img, err := decode(&slowReader{r, time.Now().Add(decodeTime)})
	if err != nil {
		return nil, errDamaged
	}
	return upright(shrink(img, side), turn), nil
}

// slowReader ends a decode that takes too long, such as a small file with thousands of passes.
type slowReader struct {
	r     io.Reader
	until time.Time
}

func (s *slowReader) Read(b []byte) (int, error) {
	if time.Now().After(s.until) {
		return 0, errors.New("took too long")
	}
	return s.r.Read(b[:min(len(b), 4096)])
}

func encode(w io.Writer, img image.Image) error {
	return jpeg.Encode(w, img, &jpeg.Options{Quality: 85})
}

// scanJPEG reads the segments before the picture: how to turn it (EXIF orientation 1-8)
// and whether it is an ordinary, not a progressive, one.
func scanJPEG(r *bufio.Reader) (turn int, baseline bool) {
	turn = 1
	r.Discard(2)
	for {
		b, err := r.ReadByte()
		if err != nil {
			return
		}
		if b != 0xff {
			continue
		}
		for b == 0xff {
			if b, err = r.ReadByte(); err != nil {
				return
			}
		}
		if b == 0 || b == 1 || b >= 0xd0 && b <= 0xd8 {
			continue // no length follows
		}
		if b == 0xda || b == 0xd9 {
			return
		}
		var l [2]byte
		if _, err := io.ReadFull(r, l[:]); err != nil {
			return
		}
		n := int(binary.BigEndian.Uint16(l[:])) - 2
		if n < 0 {
			return
		}
		if b == 0xc2 {
			return turn, false
		}
		if b == 0xc0 || b == 0xc1 {
			baseline = true
		}
		if b == 0xe1 && turn == 1 {
			seg := make([]byte, n)
			if _, err := io.ReadFull(r, seg); err != nil {
				return
			}
			if len(seg) > 6 && string(seg[:6]) == "Exif\x00\x00" {
				turn = orientation(seg[6:])
			}
		} else if _, err := r.Discard(n); err != nil {
			return
		}
	}
}

func scanWebP(r io.ReadSeeker) int {
	pos := int64(12)
	for range 100 {
		var h [8]byte
		if _, err := r.Seek(pos, io.SeekStart); err != nil {
			return 1
		}
		if _, err := io.ReadFull(r, h[:]); err != nil {
			return 1
		}
		n := int64(binary.LittleEndian.Uint32(h[4:]))
		if string(h[:4]) == "EXIF" && n < 1<<20 {
			b := make([]byte, n)
			if _, err := io.ReadFull(r, b); err != nil {
				return 1
			}
			if len(b) > 6 && string(b[:6]) == "Exif\x00\x00" {
				b = b[6:]
			}
			return orientation(b)
		}
		pos += 8 + n + n&1
	}
	return 1
}

// orientation reads tag 0x0112 from the first directory of a TIFF structure.
func orientation(b []byte) int {
	if len(b) < 8 {
		return 1
	}
	var o binary.ByteOrder = binary.LittleEndian
	if b[0] == 'M' {
		o = binary.BigEndian
	}
	at := int64(o.Uint32(b[4:]))
	if at+2 > int64(len(b)) {
		return 1
	}
	n := int64(o.Uint16(b[at:]))
	for i := range n {
		e := at + 2 + 12*i
		if e+12 > int64(len(b)) {
			return 1
		}
		if o.Uint16(b[e:]) == 0x0112 {
			if v := int(o.Uint16(b[e+8:])); v >= 1 && v <= 8 {
				return v
			}
			return 1
		}
	}
	return 1
}

// upright undoes an EXIF orientation.
func upright(src *image.RGBA, turn int) *image.RGBA {
	if turn == 1 {
		return src
	}
	w, h := src.Rect.Dx(), src.Rect.Dy()
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	if turn >= 5 {
		dst = image.NewRGBA(image.Rect(0, 0, h, w))
	}
	for y := range h {
		for x := range w {
			dx, dy := x, y
			switch turn {
			case 2:
				dx = w - 1 - x
			case 3:
				dx, dy = w-1-x, h-1-y
			case 4:
				dy = h - 1 - y
			case 5:
				dx, dy = y, x
			case 6:
				dx, dy = h-1-y, x
			case 7:
				dx, dy = h-1-y, w-1-x
			case 8:
				dx, dy = y, w-1-x
			}
			copy(dst.Pix[dst.PixOffset(dx, dy):][:4], src.Pix[src.PixOffset(x, y):][:4])
		}
	}
	return dst
}

// share says how one source column or row spreads over two neighbouring target ones.
type share struct {
	at     int
	w1, w2 uint64
}

func shares(from, to int) []share {
	out := make([]share, from)
	for i := range out {
		a := i * to
		edge := (a/from + 1) * from
		out[i] = share{a / from, uint64(min(a+to, edge) - a), uint64(max(a+to-edge, 0))}
	}
	return out
}

// shrink scales a picture down so its longest side is at most side (never up), by averaging
// the area behind each pixel. It works row by row, so it needs little memory whatever the size.
func shrink(src image.Image, side int) *image.RGBA {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	dw, dh := sw, sh
	if long := max(sw, sh); long > side {
		dw, dh = max(1, sw*side/long), max(1, sh*side/long)
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	row := image.NewRGBA(image.Rect(0, 0, sw, 1))
	xs, ys := shares(sw, dw), shares(sh, dh)
	line, sum := make([]uint64, 3*(dw+1)), make([]uint64, 3*dw)
	total := uint64(sw) * uint64(sh)
	white := image.NewUniform(color.White)
	for y := range sh {
		draw.Draw(row, row.Rect, white, image.Point{}, draw.Src)
		draw.Draw(row, row.Rect, src, image.Pt(b.Min.X, b.Min.Y+y), draw.Over)
		clear(line)
		for x, s := range xs {
			p, l := row.Pix[4*x:4*x+3], line[3*s.at:3*s.at+6]
			for c := range 3 {
				v := uint64(p[c])
				l[c] += v * s.w1
				l[c+3] += v * s.w2
			}
		}
		s := ys[y]
		for i := range sum {
			sum[i] += line[i] * s.w1
		}
		if y == sh-1 || ys[y+1].at != s.at {
			out := dst.Pix[dst.PixOffset(0, s.at):]
			for x := range dw {
				for c := range 3 {
					out[4*x+c] = uint8((sum[3*x+c] + total/2) / total)
				}
				out[4*x+3] = 255
			}
			for i := range sum {
				sum[i] = line[i] * s.w2
			}
		}
	}
	return dst
}
