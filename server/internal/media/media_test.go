package media

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The videos in testdata were made with ffmpeg's test picture. They hold made-up
// "secrets" where cameras put theirs: location atoms, titles, a timed track with a
// position, a position inside the H.264 data, and the encoder's name.
var secrets = []string{"51.5", "SECRET", "x264", "x265", "Lavf", "2026", "SN12345", "com.apple", "GPS", "Exif", "creation"}

func process(t *testing.T, data []byte) (Result, []byte, string, error) {
	t.Helper()
	d := t.TempDir()
	in, out := filepath.Join(d, "original"), filepath.Join(d, "clean")
	if err := os.WriteFile(in, data, 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := Process(context.Background(), in, out)
	b, _ := os.ReadFile(filepath.Join(out, FileName))
	return res, b, out, err
}

func noSecrets(t *testing.T, b []byte) {
	t.Helper()
	for _, s := range secrets {
		if bytes.Contains(b, []byte(s)) {
			t.Errorf("%q is still in the file", s)
		}
	}
}

func TestVideosLoseTheirMetadata(t *testing.T) {
	for name, typ := range map[string]string{"phone.mp4": "video/mp4", "iphone.mov": "video/quicktime", "clip.webm": "video/webm"} {
		t.Run(name, func(t *testing.T) {
			in, err := os.ReadFile("testdata/" + name)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Contains(in, []byte("51.5")) && !bytes.Contains(in, []byte("SECRET")) {
				t.Fatal("the test file holds nothing to remove")
			}
			res, out, _, err := process(t, in)
			if err != nil || res.Type != typ || res.HasThumb {
				t.Fatalf("%+v %v", res, err)
			}
			noSecrets(t, out)
			if len(out) < len(in)/2 {
				t.Fatalf("only %d of %d bytes left", len(out), len(in))
			}
			// A cleaned file is a good input again and doesn't change any more.
			if _, again, _, err := process(t, out); err != nil || !bytes.Equal(again, out) {
				t.Fatalf("second pass: %d and %d bytes, %v", len(out), len(again), err)
			}
			// Cut off anywhere it must fail or give a clean file, never crash.
			for n := 0; n < len(in); n += 1 + len(in)/60 {
				if _, out, _, err := process(t, in[:n]); err == nil {
					noSecrets(t, out)
				}
			}
		})
	}
}

func FuzzVideo(f *testing.F) {
	for _, name := range []string{"phone.mp4", "iphone.mov", "clip.webm"} {
		b, err := os.ReadFile("testdata/" + name)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		start := time.Now()
		defer func() {
			if d := time.Since(start); d > 2*time.Second {
				t.Fatalf("took %s", d)
			}
		}()
		clean := cleanMP4
		if sniff(b) == webmVideo {
			clean = cleanWebM
		}
		write, _, err := clean(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			return
		}
		var out bytes.Buffer
		if write(&out) == nil && out.Len() > 60*len(b)+10000 {
			t.Fatalf("%d bytes became %d", len(b), out.Len())
		}
	})
}

// exif is a TIFF block with an orientation and a made-up camera name.
func exif(turn uint16) []byte {
	b := []byte("MM\x00\x2a\x00\x00\x00\x08\x00\x02")
	b = append(b, "\x01\x0f\x00\x02\x00\x00\x00\x0a\x00\x00\x00\x26"...) // Make, at 38
	b = append(b, "\x01\x12\x00\x03\x00\x00\x00\x01"...)
	b = binary.BigEndian.AppendUint16(b, turn)
	b = append(b, 0, 0, 0, 0, 0, 0)
	return append(b, "SECRETCAM\x00"...)
}

func photoFile(t *testing.T, w, h int, turn uint16) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.RGBA{0, 0, 255, 255}
			if x < w/2 && y < h/2 {
				c = color.RGBA{255, 0, 0, 255} // top left
			}
			img.SetRGBA(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	seg := append([]byte("Exif\x00\x00"), exif(turn)...)
	out := append([]byte{0xff, 0xd8, 0xff, 0xe1}, binary.BigEndian.AppendUint16(nil, uint16(len(seg)+2))...)
	out = append(out, seg...)
	out = append(out, b.Bytes()[2:]...)
	return append(out, "SECRET video behind the photo"...)
}

func TestPhotosAreTurnedShrunkAndClean(t *testing.T) {
	// Where the red corner of the stored picture is once it is shown upright.
	corner := map[uint16][2]bool{1: {false, false}, 2: {true, false}, 3: {true, true}, 4: {false, true},
		5: {false, false}, 6: {true, false}, 7: {true, true}, 8: {false, true}}
	for turn, want := range corner {
		res, out, dir, err := process(t, photoFile(t, 3000, 2000, turn))
		if err != nil {
			t.Fatal(err)
		}
		noSecrets(t, out)
		w, h := 2560, 1706
		if turn >= 5 {
			w, h = h, w
		}
		if res.Type != "image/jpeg" || res.Width != w || res.Height != h || !res.HasThumb {
			t.Fatalf("orientation %d: %+v", turn, res)
		}
		for _, name := range []string{FileName, ThumbName} {
			b, _ := os.ReadFile(filepath.Join(dir, name))
			img, err := jpeg.Decode(bytes.NewReader(b))
			if err != nil {
				t.Fatal(err)
			}
			at := img.Bounds()
			x, y := at.Dx()/8, at.Dy()/8
			if want[0] {
				x = at.Dx() - x
			}
			if want[1] {
				y = at.Dy() - y
			}
			if r, _, b, _ := img.At(x, y).RGBA(); r < 0xe000 || b > 0x2000 {
				t.Errorf("orientation %d: %s is turned wrong", turn, name)
			}
		}
	}
}

func TestShrinkAveragesAndPutsWhiteBehind(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 1001, 700))
	for y := range 700 {
		for x := range 1001 {
			if (x+y)%2 == 0 {
				src.SetNRGBA(x, y, color.NRGBA{0, 0, 0, 255}) // the rest is transparent
			}
		}
	}
	got := shrink(src, 100)
	if got.Rect.Dx() != 100 || got.Rect.Dy() != 69 {
		t.Fatal(got.Rect)
	}
	for _, p := range []image.Point{{0, 0}, {50, 30}, {99, 68}} {
		if c := got.RGBAAt(p.X, p.Y); c.R < 125 || c.R > 130 || c.A != 255 {
			t.Fatalf("%v: %v", p, c)
		}
	}
}

func TestBadFilesAreRefused(t *testing.T) {
	// A tiny PNG that claims 50000 x 50000 pixels.
	var b bytes.Buffer
	png.Encode(&b, image.NewGray(image.Rect(0, 0, 1, 1)))
	bomb := b.Bytes()
	binary.BigEndian.PutUint32(bomb[16:], 50000)
	binary.BigEndian.PutUint32(bomb[20:], 50000)
	binary.BigEndian.PutUint32(bomb[29:], crc(bomb[12:29]))
	mp4, _ := os.ReadFile("testdata/phone.mp4")
	for name, x := range map[string]struct {
		data []byte
		want string
	}{
		"bomb":      {bomb, "too many pixels"},
		"html":      {[]byte("<html><script>alert(1)</script>"), "only JPEG"},
		"svg":       {[]byte("<svg xmlns='http://www.w3.org/2000/svg'/>"), "only JPEG"},
		"heic":      {[]byte("\x00\x00\x00\x18ftypheic\x00\x00\x00\x00mif1heic"), "HEIC"},
		"empty":     {nil, "only JPEG"},
		"cut":       {photoFile(t, 300, 200, 1)[:900], "damaged"},
		"fragments": {append(bytes.Clone(mp4[:32]), mk("moof", nil)...), "fragmented"},
	} {
		_, _, _, err := process(t, x.data)
		var r Refused
		if !errors.As(err, &r) || !strings.Contains(err.Error(), x.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func crc(b []byte) uint32 {
	c := ^uint32(0)
	for _, x := range b {
		c ^= uint32(x)
		for range 8 {
			c = c>>1 ^ 0xedb88320&-(c&1)
		}
	}
	return ^c
}
