package media

import (
	"bufio"
	"encoding/binary"
	"io"
	"slices"
	"sort"
)

// MP4 and QuickTime files are a tree of boxes: "moov" holds tables that say where in the
// file ("mdat") the samples of each track are. Phones put the place a video was made in
// moov (udta, meta, uuid), in extra tracks (a position every second), and cameras also in
// free space or inside the video data. cleanMP4 therefore writes a new moov from the parts
// below, and a new mdat with only the samples of the video and sound tracks it keeps.

const (
	maxMoov   = 16 << 20 // hours of video
	maxChunks = 1_000_000
	maxSample = 64 << 20
)

const (
	errFragment = Refused("this kind of MP4 (fragmented) can't be used; save the video as an ordinary MP4")
	errVideo    = Refused("the video's picture format isn't supported (H.264, HEVC, VP9 and AV1 are)")
	errSound    = Refused("the video's sound format isn't supported (AAC, Opus, ALAC, AC-3 and MP3 are)")
)

// Sample formats that are kept, and the boxes kept inside their descriptions.
var (
	mp4Video4 = set("avc1", "avc3", "hvc1", "hev1", "dvh1", "dvhe", "vp08", "vp09", "av01")
	mp4Sound4 = set("mp4a", "Opus", "alac", "ac-3", "ec-3", "fLaC", ".mp3", "samr", "sawb")
	mp4Config = set("avcC", "hvcC", "vpcC", "av1C", "dvcC", "dvvC", "colr", "pasp", "clap", "fiel", "mdcv", "clli",
		"esds", "dOps", "dac3", "dec3", "dfLa", "alac", "damr", "chan", "btrt")
	mp4Wave = set("frma", "mp4a", "esds", "alac", "enda", "\x00\x00\x00\x00")
)

func set(s ...string) map[string]bool {
	m := map[string]bool{}
	for _, x := range s {
		m[x] = true
	}
	return m
}

type box struct {
	typ  string
	body []byte
}

func u32(b []byte) uint32 { return binary.BigEndian.Uint32(b) }

// boxes splits the content of a container box.
func boxes(b []byte) ([]box, error) {
	var out []box
	for len(b) >= 8 {
		n, head := uint64(u32(b)), 8
		switch {
		case n == 1:
			if len(b) < 16 {
				return nil, errDamaged
			}
			n, head = binary.BigEndian.Uint64(b[8:]), 16
		case n == 0:
			n = uint64(len(b))
		}
		if n < uint64(head) || n > uint64(len(b)) {
			return nil, errDamaged
		}
		out = append(out, box{string(b[4:8]), b[head:n]})
		b = b[n:]
	}
	return out, nil
}

func mk(typ string, parts ...[]byte) []byte {
	n := 8
	for _, p := range parts {
		n += len(p)
	}
	out := binary.BigEndian.AppendUint32(make([]byte, 0, n), uint32(n))
	out = append(out, typ...)
	for _, p := range parts {
		out = append(out, p...)
	}
	return out
}

// find returns the only box of a type; ok is false when it is missing.
func find(bs []box, typ string) (body []byte, ok bool) {
	for _, b := range bs {
		if b.typ == typ {
			return b.body, true
		}
	}
	return nil, false
}

// header copies a full box of fixed length (v0 or v1 long) without its two dates.
func header(b []byte, v0, v1 int) ([]byte, error) {
	n, date := v0, 4
	if len(b) > 0 && b[0] == 1 {
		n, date = v1, 8
	}
	if len(b) < n {
		return nil, errDamaged
	}
	out := slices.Clone(b[:n])
	clear(out[4 : 4+2*date])
	return out, nil
}

// table copies a full box that is a count (at offset 4+skip) and entries of the given size.
func table(b []byte, skip, entry int) ([]byte, error) {
	if len(b) < 8+skip {
		return nil, errDamaged
	}
	n := 8 + skip + int(u32(b[4+skip:]))*entry
	if n > len(b) {
		return nil, errDamaged
	}
	return b[:n], nil
}

type track struct {
	video  bool
	head   []byte   // tkhd and edts
	media  []byte   // mdhd and hdlr
	minf   []byte   // everything in minf before stbl
	tables [][]byte // everything in stbl but the chunk offsets
	sizes  []byte   // stsz entries
	same   int64    // or the size of every sample
	count  int64
	runs   []byte // stsc entries
	chunks []int64
	nal    int // length of the size before each NAL unit; 0 = not H.264 or HEVC
	hevc   bool
}

func (t *track) size(i int64) int64 {
	if t.same > 0 {
		return t.same
	}
	return int64(u32(t.sizes[4*i:]))
}

// chunk is a run of samples of one track that lie together.
type chunk struct {
	t              *track
	index          int
	from, to       int64 // position in the old file, position in the new mdat
	first, samples int64
	size           int64
}

func cleanMP4(f io.ReaderAt, size int64) (func(io.Writer) error, string, error) {
	moov, quicktime, err := readMoov(f, size)
	if err != nil {
		return nil, "", err
	}
	bs, err := boxes(moov)
	if err != nil {
		return nil, "", err
	}
	if _, ok := find(bs, "mvex"); ok {
		return nil, "", errFragment
	}
	b, _ := find(bs, "mvhd")
	mvhd, err := header(b, 100, 112)
	if err != nil {
		return nil, "", err
	}
	var tracks []*track
	sound, video := false, false // was there any sound; is there a usable picture
	for _, b := range bs {
		if b.typ != "trak" {
			continue
		}
		t, isSound, err := readTrack(b.body, size, quicktime)
		if err != nil {
			return nil, "", err
		}
		sound = sound || isSound
		if t != nil {
			tracks = append(tracks, t)
			video = video || t.video && t.count > 0
		}
	}
	if !video {
		return nil, "", errVideo
	}
	if sound && !slices.ContainsFunc(tracks, func(t *track) bool { return !t.video }) {
		return nil, "", errSound
	}
	plan, total, err := planChunks(tracks, size)
	if err != nil {
		return nil, "", err
	}

	ftyp, typ := mk("ftyp", []byte("isom\x00\x00\x02\x00isomiso2mp41")), "video/mp4"
	if quicktime {
		ftyp, typ = mk("ftyp", []byte("qt  \x00\x00\x00\x00qt  ")), "video/quicktime"
	}
	// The offsets depend on the length of moov, which doesn't depend on the offsets.
	for _, t := range tracks {
		t.chunks = make([]int64, len(t.chunks))
	}
	base := int64(len(ftyp) + len(buildMoov(mvhd, tracks)) + 8)
	if base+total > 1<<32-1 {
		return nil, "", Refused("the video is too large (4 GB at most)")
	}
	for _, c := range plan {
		c.t.chunks[c.index] = base + c.to
	}
	head := append(ftyp, buildMoov(mvhd, tracks)...)
	head = binary.BigEndian.AppendUint32(head, uint32(total+8))
	head = append(head, "mdat"...)
	return func(w io.Writer) error { return writeMP4(w, f, head, plan) }, typ, nil
}

func readMoov(f io.ReaderAt, size int64) (moov []byte, quicktime bool, err error) {
	var h [16]byte
	for pos, n := int64(0), 0; pos+8 <= size; n++ {
		if n > 10000 {
			return nil, false, errDamaged
		}
		if m, err := f.ReadAt(h[:], pos); err != nil && err != io.EOF {
			return nil, false, err
		} else {
			clear(h[m:])
		}
		l, head := int64(u32(h[:])), int64(8)
		switch l {
		case 1:
			l, head = int64(binary.BigEndian.Uint64(h[8:])), 16
		case 0:
			l = size - pos
		}
		if l < head || l > size-pos {
			break // cut off, or something added behind the video
		}
		switch string(h[4:8]) {
		case "ftyp":
			quicktime = string(h[8:12]) == "qt  "
		case "moof":
			return nil, false, errFragment
		case "moov":
			if moov != nil || l > maxMoov {
				return nil, false, errDamaged
			}
			moov = make([]byte, l-head)
			if _, err := f.ReadAt(moov, pos+head); err != nil && err != io.EOF {
				return nil, false, err
			}
		}
		pos += l
	}
	if moov == nil {
		return nil, false, errDamaged
	}
	return moov, quicktime, nil
}

// readTrack returns nil for a track that isn't video or sound, or not in a known format.
func readTrack(b []byte, size int64, quicktime bool) (t *track, sound bool, err error) {
	trak, err := boxes(b)
	if err != nil {
		return nil, false, err
	}
	b, _ = find(trak, "mdia")
	mdia, err := boxes(b)
	if err != nil {
		return nil, false, err
	}
	hdlr, _ := find(mdia, "hdlr")
	if len(hdlr) < 12 {
		return nil, false, errDamaged
	}
	handler := string(hdlr[8:12])
	if handler != "vide" && handler != "soun" {
		return nil, false, nil
	}
	sound = handler == "soun"
	t = &track{video: !sound}

	b, _ = find(trak, "tkhd")
	tkhd, err := header(b, 84, 96)
	if err != nil {
		return nil, sound, err
	}
	t.head = mk("tkhd", tkhd)
	b, _ = find(trak, "edts")
	edts, err := boxes(b)
	if err != nil {
		return nil, sound, err
	}
	if b, ok := find(edts, "elst"); ok {
		entry := 12
		if len(b) > 0 && b[0] == 1 {
			entry = 20
		}
		if b, err = table(b, 0, entry); err != nil {
			return nil, sound, err
		}
		t.head = append(t.head, mk("edts", mk("elst", b))...)
	}
	b, _ = find(mdia, "mdhd")
	mdhd, err := header(b, 24, 36)
	if err != nil {
		return nil, sound, err
	}
	kind := []byte("\x00\x00\x00\x00\x00\x00\x00\x00")
	if quicktime {
		kind = []byte("\x00\x00\x00\x00mhlr")
	}
	t.media = append(mk("mdhd", mdhd), mk("hdlr", kind, []byte(handler), make([]byte, 13))...)

	if sound {
		t.minf = mk("smhd", make([]byte, 8))
	} else {
		t.minf = mk("vmhd", []byte{0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0})
	}
	if quicktime {
		t.minf = append(t.minf, mk("hdlr", []byte("\x00\x00\x00\x00dhlrurl "), make([]byte, 13))...)
	}
	// The samples are in this file: any other reference could hold a path.
	t.minf = append(t.minf, mk("dinf", mk("dref", []byte{0, 0, 0, 0, 0, 0, 0, 1}, mk("url ", []byte{0, 0, 0, 1})))...)

	b, _ = find(mdia, "minf")
	minf, err := boxes(b)
	if err != nil {
		return nil, sound, err
	}
	b, _ = find(minf, "stbl")
	stbl, err := boxes(b)
	if err != nil {
		return nil, sound, err
	}
	b, _ = find(stbl, "stsd")
	stsd, err := t.describe(b)
	if err != nil || stsd == nil {
		return nil, sound, err
	}
	t.tables = append(t.tables, mk("stsd", stsd))
	return t, sound, t.readTables(stbl, size)
}

// describe rebuilds the sample descriptions; nil means the format isn't supported.
func (t *track) describe(b []byte) ([]byte, error) {
	if len(b) < 8 || b[0] != 0 {
		return nil, errDamaged
	}
	entries, err := boxes(b[8:])
	if err != nil || len(entries) == 0 {
		return nil, errDamaged
	}
	known, fixed := mp4Video4, 78
	if !t.video {
		known, fixed = mp4Sound4, 28
	}
	out := binary.BigEndian.AppendUint32(make([]byte, 4), uint32(len(entries)))
	for i, e := range entries {
		if !known[e.typ] {
			return nil, nil
		}
		n := fixed
		if !t.video && len(e.body) >= 10 {
			switch binary.BigEndian.Uint16(e.body[8:]) { // QuickTime's longer sound descriptions
			case 1:
				n += 16
			case 2:
				n += 36
			}
		}
		if len(e.body) < n {
			return nil, errDamaged
		}
		fix := slices.Clone(e.body[:n])
		clear(fix[:7])
		fix[7] = 1        // the one entry in dref
		clear(fix[10:16]) // revision and vendor
		if t.video {
			clear(fix[42:74]) // name of the encoder, often of the camera
		}
		kids, err := boxes(e.body[n:])
		if err != nil {
			return nil, err
		}
		nal, hevc := 0, false
		for _, k := range kids {
			body := slices.Clone(k.body)
			switch {
			case k.typ == "wave" && !t.video:
				inner, err := boxes(body)
				if err != nil {
					return nil, err
				}
				body = nil
				for _, w := range inner {
					if mp4Wave[w.typ] {
						body = append(body, mk(w.typ, w.body)...)
					}
				}
			case !mp4Config[k.typ]:
				continue
			case k.typ == "avcC":
				if len(body) < 7 {
					return nil, errDamaged
				}
				nal = int(body[4]&3) + 1
			case k.typ == "hvcC":
				if len(body) < 23 {
					return nil, errDamaged
				}
				nal, hevc = int(body[21]&3)+1, true
				if err := scrubHvcC(body); err != nil {
					return nil, err
				}
			}
			fix = append(fix, mk(k.typ, body)...)
		}
		switch e.typ {
		case "avc1", "avc3", "hvc1", "hev1", "dvh1", "dvhe":
			if nal == 0 {
				return nil, errDamaged
			}
		}
		if i > 0 && (nal != t.nal || hevc != t.hevc) {
			return nil, errDamaged
		}
		t.nal, t.hevc = nal, hevc
		out = append(out, mk(e.typ, fix)...)
	}
	return out, nil
}

func (t *track) readTables(stbl []box, size int64) error {
	for _, x := range []struct {
		typ   string
		entry int
	}{{"stts", 8}, {"ctts", 8}, {"stss", 4}, {"stps", 4}} {
		if b, ok := find(stbl, x.typ); ok {
			b, err := table(b, 0, x.entry)
			if err != nil {
				return err
			}
			t.tables = append(t.tables, mk(x.typ, b))
		} else if x.typ == "stts" {
			return errDamaged
		}
	}
	b, _ := find(stbl, "stsc")
	stsc, err := table(b, 0, 12)
	if err != nil {
		return err
	}
	t.runs = stsc[8:]
	b, _ = find(stbl, "stsz")
	if len(b) < 12 {
		return errDamaged
	}
	t.same, t.count = int64(u32(b[4:])), int64(u32(b[8:]))
	if t.same > 0 {
		b = b[:12]
		if t.count > size/t.same {
			return errDamaged
		}
	} else if b, err = table(b, 4, 4); err != nil {
		return err
	}
	t.sizes = b[12:]
	t.tables = append(t.tables, mk("stsc", stsc), mk("stsz", b))

	if b, ok := find(stbl, "stco"); ok {
		if b, err = table(b, 0, 4); err != nil {
			return err
		}
		for b = b[8:]; len(b) > 0; b = b[4:] {
			t.chunks = append(t.chunks, int64(u32(b)))
		}
		return nil
	}
	b, _ = find(stbl, "co64")
	if b, err = table(b, 0, 8); err != nil {
		return err
	}
	for b = b[8:]; len(b) > 0; b = b[8:] {
		t.chunks = append(t.chunks, int64(binary.BigEndian.Uint64(b)))
	}
	return nil
}

// planChunks finds every chunk's place in the old file and gives it one in the new mdat,
// in the old order, so sound and picture stay close together.
func planChunks(tracks []*track, size int64) ([]*chunk, int64, error) {
	var plan []*chunk
	total := int64(0)
	for _, t := range tracks {
		next, per, runs := int64(0), int64(0), t.runs
		for i, from := range t.chunks {
			if len(runs) > 0 && int64(u32(runs)) == int64(i)+1 {
				per, runs = int64(u32(runs[4:])), runs[12:]
			}
			c := &chunk{t: t, index: i, from: from, first: next, samples: min(per, t.count-next)}
			if t.same > 0 {
				c.size = t.same * c.samples
			} else {
				for s := range c.samples {
					c.size += t.size(next + s)
				}
			}
			next += c.samples
			total += c.size
			// Chunks that share data would let a small file grow into a huge one.
			if len(plan) >= maxChunks || from < 0 || from > size || c.size > size-from || total > size {
				return nil, 0, errDamaged
			}
			plan = append(plan, c)
		}
		if next != t.count || len(runs) > 0 {
			return nil, 0, errDamaged
		}
	}
	sort.SliceStable(plan, func(a, b int) bool { return plan[a].from < plan[b].from })
	at := int64(0)
	for _, c := range plan {
		c.to = at
		at += c.size
	}
	return plan, total, nil
}

func buildMoov(mvhd []byte, tracks []*track) []byte {
	parts := [][]byte{mk("mvhd", mvhd)}
	for _, t := range tracks {
		stco := binary.BigEndian.AppendUint32(make([]byte, 4), uint32(len(t.chunks)))
		for _, c := range t.chunks {
			stco = binary.BigEndian.AppendUint32(stco, uint32(c))
		}
		stbl := mk("stbl", append(slices.Clone(t.tables), mk("stco", stco))...)
		parts = append(parts, mk("trak", t.head, mk("mdia", t.media, mk("minf", t.minf, stbl))))
	}
	return mk("moov", parts...)
}

func writeMP4(w io.Writer, f io.ReaderAt, head []byte, plan []*chunk) error {
	out := bufio.NewWriterSize(w, 1<<20)
	if _, err := out.Write(head); err != nil {
		return err
	}
	var buf []byte
	for _, c := range plan {
		if c.t.nal == 0 {
			if n, err := io.Copy(out, io.NewSectionReader(f, c.from, c.size)); err != nil {
				return err
			} else if n != c.size {
				return errDamaged
			}
			continue
		}
		pos := c.from
		for i := range c.samples {
			n := c.t.size(c.first + i)
			if n > maxSample {
				return errDamaged
			}
			buf = slices.Grow(buf[:0], int(n))[:n]
			if _, err := io.ReadFull(io.NewSectionReader(f, pos, n), buf); err != nil {
				return err
			}
			if err := scrubSample(buf, c.t.nal, c.t.hevc); err != nil {
				return err
			}
			if _, err := out.Write(buf); err != nil {
				return err
			}
			pos += n
		}
	}
	return out.Flush()
}

// ---------------------------------------------------------------- inside H.264 and HEVC

// Some cameras write their position into the video data itself, as "user data" messages
// (SEI) or as units of a private type. Those units become filler of the same length, which
// decoders skip.

func scrubSample(b []byte, nal int, hevc bool) error {
	for len(b) > 0 {
		if len(b) < nal {
			return errDamaged
		}
		n := 0
		for _, x := range b[:nal] {
			n = n<<8 | int(x)
		}
		b = b[nal:]
		if n < 0 || n > len(b) {
			return errDamaged
		}
		scrubNAL(b[:n], hevc)
		b = b[n:]
	}
	return nil
}

func scrubHvcC(b []byte) error {
	p := b[23:]
	for range b[22] {
		if len(p) < 3 {
			return errDamaged
		}
		n := int(binary.BigEndian.Uint16(p[1:]))
		p = p[3:]
		for range n {
			if len(p) < 2 || len(p)-2 < int(binary.BigEndian.Uint16(p)) {
				return errDamaged
			}
			l := int(binary.BigEndian.Uint16(p))
			scrubNAL(p[2:2+l], true)
			p = p[2+l:]
		}
	}
	return nil
}

func scrubNAL(b []byte, hevc bool) {
	if hevc {
		if len(b) < 2 {
			return
		}
		t := b[0] >> 1 & 0x3f
		if (t == 39 || t == 40) && hasUserData(b[2:]) || t >= 48 && t <= 61 {
			b[0] = b[0]&0x81 | 38<<1
			fill(b[2:])
		}
		return
	}
	if len(b) == 0 {
		return
	}
	if t := b[0] & 0x1f; t == 6 && hasUserData(b[1:]) || t >= 24 {
		b[0] = 12
		fill(b[1:])
	}
}

func fill(b []byte) {
	for i := range b {
		b[i] = 0xff
	}
	if len(b) > 0 {
		b[len(b)-1] = 0x80
	}
}

// hasUserData looks for an "unregistered user data" message (type 5) in an SEI unit, and
// says yes when the unit can't be read.
func hasUserData(esc []byte) bool {
	b := make([]byte, 0, len(esc))
	zeros := 0
	for _, x := range esc { // undo the escaping of 00 00 0x
		if zeros >= 2 && x == 3 {
			zeros = 0
			continue
		}
		if x == 0 {
			zeros++
		} else {
			zeros = 0
		}
		b = append(b, x)
	}
	for len(b) > 0 && b[0] != 0x80 {
		var v [2]int // type and size
		for i := range v {
			for len(b) > 0 && b[0] == 0xff {
				v[i] += 255
				b = b[1:]
			}
			if len(b) == 0 {
				return true
			}
			v[i] += int(b[0])
			b = b[1:]
		}
		if v[0] == 5 || v[1] > len(b) {
			return true
		}
		b = b[v[1]:]
	}
	return false
}
