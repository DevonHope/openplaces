// Package media turns uploaded photos and videos into files that are safe to show:
// without location, camera details or any other metadata.
//
// Nothing is copied unless it is known to be needed. Photos are decoded and encoded
// again, so only the pixels remain. Videos keep their pictures and sound as they are,
// but the container around them is written anew from a list of allowed parts, and only
// the data of the kept video and sound tracks is copied. All of it is plain Go, so a
// malformed file can fail but not corrupt memory.
package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// Refused explains to the user why a file can't be used.
type Refused string

func (r Refused) Error() string { return string(r) }

const (
	errKind    = Refused("only JPEG, PNG and WebP photos and MP4, MOV and WebM videos can be added")
	errHEIC    = Refused("HEIC and AVIF photos can't be used here; send the photo as JPEG")
	errDamaged = Refused("the file is damaged or incomplete")
)

// Result describes the files Process wrote.
type Result struct {
	Type          string // Content-Type of FileName
	Width, Height int    // photos only
	HasThumb      bool
	Bytes         int64
}

// Names of the files in an item's folder.
const (
	FileName  = "file"
	ThumbName = "thumb.jpg"
)

const (
	photoSide  = 2560 // longest side of a stored photo
	thumbSide  = 480
	posterSide = 960
	// MaxPhoto is the largest photo file that is read.
	MaxPhoto = 60 << 20
)

type kind int

const (
	unknown kind = iota
	jpegPhoto
	pngPhoto
	webpPhoto
	mp4Video
	webmVideo
	heicPhoto
)

// sniff tells the kind from the first bytes; names and claimed types don't count.
func sniff(b []byte) kind {
	switch {
	case bytes.HasPrefix(b, []byte("\xff\xd8\xff")):
		return jpegPhoto
	case bytes.HasPrefix(b, []byte("\x89PNG\r\n\x1a\n")):
		return pngPhoto
	case len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return webpPhoto
	case bytes.HasPrefix(b, []byte("\x1a\x45\xdf\xa3")):
		return webmVideo
	case len(b) >= 12 && string(b[4:8]) == "ftyp":
		switch string(b[8:12]) {
		case "heic", "heix", "heim", "heis", "hevc", "hevx", "mif1", "mif2", "msf1", "avif", "avis":
			return heicPhoto
		}
		return mp4Video
	}
	return unknown
}

func sniffFile(f io.ReaderAt) (kind, error) {
	b := make([]byte, 16)
	n, err := f.ReadAt(b, 0)
	if err != nil && err != io.EOF {
		return unknown, err
	}
	return sniff(b[:n]), nil
}

// one lets a single file be processed at a time: a large photo needs a few hundred MB.
var one = make(chan struct{}, 1)

func turn(ctx context.Context) (func(), error) {
	select {
	case one <- struct{}{}:
		return func() { <-one }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// Process reads the uploaded file at path and writes the clean version, and for photos a
// preview picture, into the new folder dir. A Refused error means the file itself is at fault.
func Process(ctx context.Context, path, dir string) (Result, error) {
	var res Result
	done, err := turn(ctx)
	if err != nil {
		return res, err
	}
	defer done()
	f, err := os.Open(path)
	if err != nil {
		return res, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return res, err
	}
	k, err := sniffFile(f)
	if err != nil {
		return res, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return res, err
	}
	switch k {
	case jpegPhoto, pngPhoto, webpPhoto:
		img, err := photo(f, st.Size(), k, photoSide)
		if err != nil {
			return res, err
		}
		if err := writeFile(filepath.Join(dir, FileName), func(w io.Writer) error { return encode(w, img) }); err != nil {
			return res, err
		}
		if err := writeFile(filepath.Join(dir, ThumbName), func(w io.Writer) error { return encode(w, shrink(img, thumbSide)) }); err != nil {
			return res, err
		}
		res = Result{Type: "image/jpeg", Width: img.Rect.Dx(), Height: img.Rect.Dy(), HasThumb: true}
	case mp4Video, webmVideo:
		clean := cleanMP4
		if k == webmVideo {
			clean = cleanWebM
		}
		write, typ, err := clean(f, st.Size())
		if err != nil {
			return res, err
		}
		if err := writeFile(filepath.Join(dir, FileName), write); err != nil {
			return res, err
		}
		res = Result{Type: typ}
	case heicPhoto:
		return res, errHEIC
	default:
		return res, errKind
	}
	for _, name := range []string{FileName, ThumbName} {
		if st, err := os.Stat(filepath.Join(dir, name)); err == nil {
			res.Bytes += st.Size()
		} else if !errors.Is(err, os.ErrNotExist) {
			return res, err
		}
	}
	return res, nil
}

// Poster cleans a preview picture for a video and puts it in the item's folder.
func Poster(ctx context.Context, data []byte, dir string) error {
	done, err := turn(ctx)
	if err != nil {
		return err
	}
	defer done()
	k := sniff(data)
	if k != jpegPhoto && k != pngPhoto && k != webpPhoto {
		return Refused("the preview picture must be JPEG, PNG or WebP")
	}
	img, err := photo(bytes.NewReader(data), int64(len(data)), k, posterSide)
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(dir, ThumbName), func(w io.Writer) error { return encode(w, img) })
}

// writeFile writes a whole file or none, and has it on disk before it gets its name.
func writeFile(path string, write func(io.Writer) error) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".new-*") // mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // fails after the rename, as it should
	err = write(f)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("write %s: %w", filepath.Base(path), err)
	}
	return os.Rename(f.Name(), path)
}
