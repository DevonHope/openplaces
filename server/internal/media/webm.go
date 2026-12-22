package media

import (
	"bufio"
	"encoding/binary"
	"io"
	"math"
	"math/bits"
	"slices"
)

// WebM is a tree of elements (EBML): Info, Tracks, and Clusters that hold the frames.
// cleanWebM writes a new file with the allowed parts of Info and Tracks and the frames of
// the video and sound tracks; tags, titles, dates, attachments and other tracks stay behind.

const (
	idEBML      = 0x1A45DFA3
	idDocType   = 0x4282
	idSegment   = 0x18538067
	idInfo      = 0x1549A966
	idScale     = 0x2AD7B1
	idDuration  = 0x4489
	idTracks    = 0x1654AE6B
	idTrack     = 0xAE
	idTrackNo   = 0xD7
	idTrackType = 0x83
	idCodec     = 0x86
	idEncodings = 0x6D80
	idCluster   = 0x1F43B675
	idTime      = 0xE7
	idSimple    = 0xA3
	idGroup     = 0xA0
	idBlock     = 0xA1
	idReference = 0xFB
	idCues      = 0x1C53BB6B
)

// Elements kept inside a TrackEntry: true for a container whose content is checked too.
var webmTrack = map[uint32]bool{
	idTrackNo: false, 0x73C5: false, idTrackType: false, 0xB9: false, 0x88: false, 0x55AA: false, 0x9C: false,
	0x23E383: false, idCodec: false, 0x63A2: false, 0x56AA: false, 0x56BB: false,
	0xE0: true, 0xB0: false, 0xBA: false, 0x54B0: false, 0x54BA: false, 0x54B2: false, 0x54AA: false, 0x54BB: false,
	0x54CC: false, 0x54DD: false, 0x9A: false, 0x53B8: false,
	0x55B0: true, 0x55B1: false, 0x55B2: false, 0x55B3: false, 0x55B4: false, 0x55B5: false, 0x55B6: false, 0x55B7: false,
	0x55B8: false, 0x55B9: false, 0x55BA: false, 0x55BB: false, 0x55BC: false, 0x55BD: false,
	0x55D0: true, 0x55D1: false, 0x55D2: false, 0x55D3: false, 0x55D4: false, 0x55D5: false, 0x55D6: false, 0x55D7: false,
	0x55D8: false, 0x55D9: false, 0x55DA: false,
	0xE1: true, 0xB5: false, 0x78B5: false, 0x9F: false, 0x6264: false,
}

var webmCodecs = set("V_VP8", "V_VP9", "V_AV1", "A_OPUS")

type element struct {
	id      uint32
	start   int64 // of the id
	body    int64
	size    int64
	unknown bool // no size given: it ends where the next one of its level starts
}

func (e element) end() int64 { return e.body + e.size }

// readElement reads the head of the element at pos, which must fit before end.
func readElement(f io.ReaderAt, pos, end int64) (element, error) {
	var b [12]byte
	n, err := f.ReadAt(b[:min(12, end-pos)], pos)
	if err != nil && err != io.EOF {
		return element{}, err
	}
	h := b[:n]
	e := element{start: pos}
	if len(h) < 2 || h[0] < 0x10 {
		return e, errDamaged
	}
	l := bits.LeadingZeros8(h[0]) + 1
	if len(h) <= l || h[l] == 0 {
		return e, errDamaged
	}
	for _, x := range h[:l] {
		e.id = e.id<<8 | uint32(x)
	}
	h = h[l:]
	m := bits.LeadingZeros8(h[0]) + 1
	if len(h) < m {
		return e, errDamaged
	}
	v := uint64(h[0]) & (1<<(8-m) - 1)
	for _, x := range h[1:m] {
		v = v<<8 | uint64(x)
	}
	e.body = pos + int64(l+m)
	if v == 1<<(7*m)-1 {
		e.unknown, e.size = true, end-e.body
	} else if e.size = int64(v); e.size > end-e.body {
		return e, errDamaged
	}
	return e, nil
}

func ebml(id uint32, parts ...[]byte) []byte {
	n := 0
	for _, p := range parts {
		n += len(p)
	}
	out := ebmlHead(id, int64(n))
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

func ebmlHead(id uint32, size int64) []byte {
	b := binary.BigEndian.AppendUint32(nil, id)
	b = b[bits.LeadingZeros32(id)/8:]
	return binary.BigEndian.AppendUint64(b, 1<<56|uint64(size))
}

func ebmlUint(id uint32, v uint64) []byte {
	return ebml(id, binary.BigEndian.AppendUint64(nil, v))
}

func readUint(b []byte) (v uint64) {
	for _, x := range b[max(0, len(b)-8):] {
		v = v<<8 | uint64(x)
	}
	return v
}

// part is a piece of the new file: bytes made here, or a range of the old file.
type part struct {
	made    []byte
	from, n int64
}

type cluster struct {
	parts []part
	size  int64
	time  int64
	key   bool // has a picture to start from
	keyAt int64
}

func (c *cluster) copy(from, n int64) {
	if l := len(c.parts); l > 0 && c.parts[l-1].made == nil && c.parts[l-1].from+c.parts[l-1].n == from {
		c.parts[l-1].n += n
	} else {
		c.parts = append(c.parts, part{from: from, n: n})
	}
	c.size += n
}

func (c *cluster) add(b []byte) {
	c.parts = append(c.parts, part{made: b})
	c.size += int64(len(b))
}

var errTooLong = Refused("this WebM video is too long; cut it into parts")

type webm struct {
	f        io.ReaderAt
	info     []byte
	duration bool
	tracks   []byte
	keep     map[uint64]bool
	video    uint64 // number of the first video track
	clusters []*cluster
	last     int64 // time of the last frame
	budget   int   // elements that may still be read
}

const (
	maxElements = 1_000_000 // some three hours of video; each can take 100 bytes of memory
	maxHeader   = 1 << 20   // Info and Tracks
)

func (w *webm) next(pos, end int64) (element, error) {
	if w.budget--; w.budget < 0 {
		return element{}, errTooLong
	}
	return readElement(w.f, pos, end)
}

// small reads the content of a short element.
func (w *webm) small(e element, limit int64) ([]byte, error) {
	if e.unknown || e.size > limit {
		return nil, errDamaged
	}
	b := make([]byte, e.size)
	_, err := w.f.ReadAt(b, e.body)
	if err == io.EOF {
		err = nil
	}
	return b, err
}

func cleanWebM(f io.ReaderAt, size int64) (func(io.Writer) error, string, error) {
	w := &webm{f: f, keep: map[uint64]bool{}, budget: maxElements}
	head, err := w.next(0, size)
	if err != nil {
		return nil, "", err
	}
	if head.id != idEBML || head.unknown {
		return nil, "", errDamaged
	}
	doc := ""
	for pos := head.body; pos < head.end(); {
		e, err := w.next(pos, head.end())
		if err != nil {
			return nil, "", err
		}
		if e.id == idDocType {
			b, err := w.small(e, 32)
			if err != nil {
				return nil, "", err
			}
			doc = string(b)
		}
		pos = e.end()
	}
	if doc != "webm" {
		return nil, "", errKind
	}
	for pos := head.end(); ; {
		seg, err := w.next(pos, size)
		if err != nil {
			return nil, "", err
		}
		if seg.id == idSegment {
			if err := w.segment(seg); err != nil {
				return nil, "", err
			}
			break
		}
		pos = seg.end()
	}
	if w.video == 0 {
		return nil, "", errVideo
	}
	if len(w.clusters) == 0 {
		return nil, "", errDamaged
	}
	return w.write, "video/webm", nil
}

func (w *webm) segment(seg element) error {
	for pos := seg.body; pos < seg.end(); {
		e, err := w.next(pos, seg.end())
		if err != nil {
			return err
		}
		if e.unknown && e.id != idCluster {
			return errDamaged
		}
		end := e.end()
		switch e.id {
		case idInfo:
			err = w.readInfo(e)
		case idTracks:
			err = w.readTracks(e)
		case idCluster:
			end, err = w.readCluster(e)
		}
		if err != nil {
			return err
		}
		pos = end
	}
	return nil
}

func (w *webm) readInfo(info element) error {
	if info.size > maxHeader {
		return errDamaged
	}
	w.info, w.duration = nil, false
	for pos := info.body; pos < info.end(); {
		e, err := w.next(pos, info.end())
		if err != nil {
			return err
		}
		if e.id == idScale || e.id == idDuration {
			b, err := w.small(e, 8)
			if err != nil {
				return err
			}
			w.info = append(w.info, ebml(e.id, b)...)
			w.duration = w.duration || e.id == idDuration
		}
		pos = e.end()
	}
	return nil
}

func (w *webm) readTracks(all element) error {
	if w.tracks != nil || all.size > maxHeader {
		return errDamaged
	}
	sound, haveSound := false, false
	for pos := all.body; pos < all.end(); {
		t, err := w.next(pos, all.end())
		if err != nil {
			return err
		}
		pos = t.end()
		if t.id != idTrack {
			continue
		}
		var number, typ uint64
		codec := ""
		var clean func(element, int) ([]byte, error)
		clean = func(parent element, depth int) (out []byte, err error) {
			if depth > 4 {
				return nil, errDamaged
			}
			for pos := parent.body; pos < parent.end(); {
				e, err := w.next(pos, parent.end())
				if err != nil {
					return nil, err
				}
				pos = e.end()
				if e.id == idEncodings {
					return nil, Refused("this WebM video is packed in a way that isn't supported")
				}
				container, ok := webmTrack[e.id]
				if !ok {
					continue
				}
				var b []byte
				if container {
					b, err = clean(e, depth+1)
				} else if e.id == idCodec || e.id == 0x63A2 { // text and the decoder's settings
					b, err = w.small(e, 1024)
				} else {
					b, err = w.small(e, 8)
				}
				if err != nil {
					return nil, err
				}
				switch e.id {
				case idTrackNo:
					number = readUint(b)
				case idTrackType:
					typ = readUint(b)
				case idCodec:
					codec = string(b)
				}
				out = append(out, ebml(e.id, b)...)
			}
			return out, nil
		}
		b, err := clean(t, 1)
		if err != nil {
			return err
		}
		if typ != 1 && typ != 2 {
			continue
		}
		sound = sound || typ == 2
		if !webmCodecs[codec] || number == 0 {
			continue
		}
		haveSound = haveSound || typ == 2
		w.keep[number] = true
		if typ == 1 && w.video == 0 {
			w.video = number
		}
		w.tracks = append(w.tracks, ebml(idTrack, b)...)
	}
	if w.video == 0 {
		return errVideo
	}
	if sound && !haveSound {
		return Refused("the video's sound format isn't supported (Opus is)")
	}
	return nil
}

func (w *webm) readCluster(e element) (end int64, err error) {
	if w.tracks == nil {
		return 0, errDamaged
	}
	c := &cluster{}
	pos := e.body
	for pos < e.end() {
		k, err := w.next(pos, e.end())
		if err != nil {
			return 0, err
		}
		if e.unknown && k.id > 0xFFFFFF { // only elements of the level above have such long ids
			break
		}
		if k.unknown {
			return 0, errDamaged
		}
		pos = k.end()
		switch k.id {
		case idTime:
			b, err := w.small(k, 8)
			if err != nil {
				return 0, err
			}
			c.time = int64(readUint(b) & math.MaxInt64)
			c.add(ebml(idTime, b))
		case idSimple:
			keep, key, err := w.block(c, k)
			if err != nil {
				return 0, err
			}
			if keep {
				c.found(key)
				c.copy(k.start, k.end()-k.start)
			}
		case idGroup:
			if err := w.group(c, k); err != nil {
				return 0, err
			}
		}
	}
	w.clusters = append(w.clusters, c)
	return pos, nil
}

// found notes the first picture of a cluster that can be played from.
func (c *cluster) found(at int64) {
	if at >= 0 && !c.key {
		c.key, c.keyAt = true, at
	}
}

// block reads the head of a frame: whether its track is kept, and its time if it is a
// complete picture (otherwise -1).
func (w *webm) block(c *cluster, e element) (keep bool, key int64, err error) {
	var b [12]byte
	n, err := w.f.ReadAt(b[:min(12, e.size)], e.body)
	if err != nil && err != io.EOF {
		return false, -1, err
	}
	if n < 4 || b[0] == 0 {
		return false, -1, errDamaged
	}
	l := bits.LeadingZeros8(b[0]) + 1
	if n < l+3 {
		return false, -1, errDamaged
	}
	track := uint64(b[0]) & (1<<(8-l) - 1)
	for _, x := range b[1:l] {
		track = track<<8 | uint64(x)
	}
	if !w.keep[track] {
		return false, -1, nil
	}
	at := max(0, c.time+int64(int16(binary.BigEndian.Uint16(b[l:]))))
	w.last = max(w.last, at)
	if track != w.video || b[l+2]&0x80 == 0 {
		at = -1
	}
	return true, at, nil
}

func (w *webm) group(c *cluster, g element) error {
	var out cluster
	kept := false
	for pos := g.body; pos < g.end(); {
		e, err := w.next(pos, g.end())
		if err != nil {
			return err
		}
		pos = e.end()
		switch e.id {
		case idBlock:
			keep, _, err := w.block(c, e)
			if err != nil {
				return err
			}
			if !keep {
				return nil
			}
			kept = true
			out.copy(e.start, e.end()-e.start)
		case 0x9B, idReference, 0x75A2: // duration, reference, padding to discard
			b, err := w.small(e, 8)
			if err != nil {
				return err
			}
			out.add(ebml(e.id, b))
		}
	}
	if !kept {
		return nil
	}
	c.add(ebmlHead(idGroup, out.size))
	c.parts = append(c.parts, out.parts...)
	c.size += out.size
	return nil
}

func (w *webm) write(dst io.Writer) error {
	info := slices.Clone(w.info)
	if !w.duration { // as recorded by browsers; players then can't show how long it is
		info = append(info, ebml(idDuration, binary.BigEndian.AppendUint64(nil, math.Float64bits(float64(w.last))))...)
	}
	info = append(info, ebml(0x4D80, []byte("OpenPlaces"))...) // both names are required
	info = append(info, ebml(0x5741, []byte("OpenPlaces"))...)
	head := append(ebml(idInfo, info), ebml(idTracks, w.tracks)...)

	// The index comes before the clusters it points to; every entry has a fixed length.
	cues := func(first int64) []byte {
		var out []byte
		at := first
		for _, c := range w.clusters {
			if c.key {
				out = append(out, ebml(0xBB, ebmlUint(0xB3, uint64(c.keyAt)),
					ebml(0xB7, ebmlUint(0xF7, w.video), ebmlUint(0xF1, uint64(at))))...)
			}
			at += int64(len(ebmlHead(idCluster, 0))) + c.size
		}
		if out == nil {
			return nil
		}
		return ebml(idCues, out)
	}
	first := int64(len(head) + len(cues(0)))
	head = append(head, cues(first)...)
	size := int64(len(head))
	for _, c := range w.clusters {
		size += int64(len(ebmlHead(idCluster, 0))) + c.size
	}

	out := bufio.NewWriterSize(dst, 1<<20)
	out.Write(ebml(idEBML, ebml(0x4286, []byte{1}), ebml(0x42F7, []byte{1}), ebml(0x42F2, []byte{4}), ebml(0x42F3, []byte{8}),
		ebml(idDocType, []byte("webm")), ebml(0x4287, []byte{4}), ebml(0x4285, []byte{2})))
	out.Write(ebmlHead(idSegment, size))
	out.Write(head)
	for _, c := range w.clusters {
		out.Write(ebmlHead(idCluster, c.size))
		for _, p := range c.parts {
			if p.made != nil {
				out.Write(p.made)
			} else if n, err := io.Copy(out, io.NewSectionReader(w.f, p.from, p.n)); err != nil {
				return err
			} else if n != p.n {
				return errDamaged
			}
		}
	}
	return out.Flush() // also reports earlier write errors
}
