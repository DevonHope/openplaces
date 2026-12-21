package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"time"
)

// Notes, photos and videos that signed-in people add to places.
//
// They outlive the place record: place_key and place_name are kept with each one, a
// deleted place only empties place_id, and the trigger place_back links them again
// when a place with that key is stored. Code that merges two places must move them
// first (UPDATE ... SET place_id = <kept> WHERE place_id = <removed>, in all three tables).
//
// Files are removed after the rows: every deleted row, also one deleted by a cascade,
// leaves its id in media_trash until its files are gone, so a crash leaves no orphans.
const contribSchema = `
CREATE TABLE IF NOT EXISTS place_notes (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	place_id INTEGER REFERENCES places(id) ON DELETE SET NULL,
	place_key TEXT NOT NULL, place_name TEXT NOT NULL,
	user TEXT NOT NULL, private INTEGER NOT NULL, text TEXT NOT NULL,
	created_at TEXT NOT NULL, updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS place_media (
	id TEXT PRIMARY KEY,
	place_id INTEGER REFERENCES places(id) ON DELETE SET NULL,
	place_key TEXT NOT NULL, place_name TEXT NOT NULL,
	note_id INTEGER REFERENCES place_notes(id) ON DELETE CASCADE,
	user TEXT NOT NULL, private INTEGER NOT NULL,
	type TEXT NOT NULL, width INTEGER, height INTEGER,
	thumb INTEGER NOT NULL, bytes INTEGER NOT NULL,
	created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS media_uploads (
	id TEXT PRIMARY KEY, -- becomes the id of the photo or video
	place_id INTEGER REFERENCES places(id) ON DELETE SET NULL,
	place_key TEXT NOT NULL, place_name TEXT NOT NULL,
	note_id INTEGER REFERENCES place_notes(id) ON DELETE CASCADE,
	user TEXT NOT NULL, private INTEGER NOT NULL,
	size INTEGER NOT NULL, touched_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS media_trash (id TEXT PRIMARY KEY);
CREATE INDEX IF NOT EXISTS place_notes_place ON place_notes(place_id);
CREATE INDEX IF NOT EXISTS place_media_place ON place_media(place_id);
CREATE INDEX IF NOT EXISTS place_media_note ON place_media(note_id);
CREATE INDEX IF NOT EXISTS place_media_user ON place_media(user);
CREATE INDEX IF NOT EXISTS media_uploads_note ON media_uploads(note_id);
CREATE INDEX IF NOT EXISTS media_uploads_place ON media_uploads(place_id);
CREATE INDEX IF NOT EXISTS place_notes_lost ON place_notes(place_key) WHERE place_id IS NULL;
CREATE INDEX IF NOT EXISTS place_media_lost ON place_media(place_key) WHERE place_id IS NULL;
CREATE TRIGGER IF NOT EXISTS place_back AFTER INSERT ON places BEGIN
	UPDATE place_notes SET place_id = new.id WHERE place_id IS NULL AND place_key = new.place_key;
	UPDATE place_media SET place_id = new.id WHERE place_id IS NULL AND place_key = new.place_key;
	UPDATE media_uploads SET place_id = new.id WHERE place_id IS NULL AND place_key = new.place_key;
END;
CREATE TRIGGER IF NOT EXISTS place_media_gone AFTER DELETE ON place_media BEGIN
	INSERT OR IGNORE INTO media_trash(id) VALUES (old.id);
END;
CREATE TRIGGER IF NOT EXISTS media_uploads_gone AFTER DELETE ON media_uploads BEGIN
	INSERT OR IGNORE INTO media_trash(id) VALUES (old.id);
END;
`

func (s *Store) migrateContrib() error {
	_, err := s.db.Exec(contribSchema)
	return err
}

// MaxPerPlace limits one person's notes, and their photos and videos, on one place.
const MaxPerPlace = 100

const maxOpenUploads = 20

var (
	ErrTooManyHere = errors.New("you have reached the limit of 100 for this place")
	ErrOpenUploads = errors.New("too many unfinished uploads; finish or cancel some first")
	ErrUserQuota   = errors.New("your storage on this server is full; delete some photos or videos first")
	ErrServerQuota = errors.New("this server's storage for photos and videos is full")
)

// Visibility is "everyone" (on this server) or "me"; it is stored as private 0 or 1.
type Visibility bool

func (v Visibility) MarshalText() ([]byte, error) {
	if v {
		return []byte("me"), nil
	}
	return []byte("everyone"), nil
}

func (v *Visibility) UnmarshalText(b []byte) error {
	switch string(b) {
	case "me":
		*v = true
	case "everyone":
		*v = false
	default:
		return errors.New(`visibility must be "everyone" or "me"`)
	}
	return nil
}

// Of says where a note, photo or video belongs. PlaceID is null while the place's
// record is missing.
type Of struct {
	PlaceID    *int64     `json:"placeId"`
	PlaceName  string     `json:"placeName"`
	Author     string     `json:"author"`
	Mine       bool       `json:"mine"`
	Visibility Visibility `json:"visibility"`
}

type Note struct {
	ID int64 `json:"id"`
	Of
	Text      string  `json:"text"`
	CreatedAt string  `json:"createdAt"`
	UpdatedAt string  `json:"updatedAt"`
	Media     []Media `json:"media"`
}

type Media struct {
	ID string `json:"id"`
	Of
	NoteID    *int64 `json:"noteId"`
	Type      string `json:"type"`
	Width     *int   `json:"width"` // photos only
	Height    *int   `json:"height"`
	HasThumb  bool   `json:"hasThumb"`
	Bytes     int64  `json:"size"`
	CreatedAt string `json:"createdAt"`
}

type Contributions struct {
	Notes []Note  `json:"notes"`
	Media []Media `json:"media"` // those that belong to no note
}

const noteCols = `id, place_id, place_name, user, user = ?, private, text, created_at, updated_at`
const mediaCols = `id, place_id, place_name, user, user = ?, private, note_id, type, width, height, thumb, bytes, created_at`

type scanner interface{ Scan(...any) error }

func scanNote(r scanner) (Note, error) {
	n := Note{Media: []Media{}}
	err := r.Scan(&n.ID, &n.PlaceID, &n.PlaceName, &n.Author, &n.Mine, (*bool)(&n.Visibility), &n.Text, &n.CreatedAt, &n.UpdatedAt)
	return n, orNotFound(err)
}

func scanMedia(r scanner) (Media, error) {
	var m Media
	err := r.Scan(&m.ID, &m.PlaceID, &m.PlaceName, &m.Author, &m.Mine, (*bool)(&m.Visibility), &m.NoteID, &m.Type,
		&m.Width, &m.Height, &m.HasThumb, &m.Bytes, &m.CreatedAt)
	return m, orNotFound(err)
}

func orNotFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

func collectRows[T any](rows *sql.Rows, err error, scan func(scanner) (T, error)) ([]T, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []T{}
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// PlaceContributions returns what user may see on a place, newest first.
func (s *Store) PlaceContributions(ctx context.Context, user string, place int64) (Contributions, error) {
	return s.contributions(ctx, user, `place_id = ? AND (private = 0 OR user = ?)`, place, user)
}

// UserContributions returns everything user added, also where the place's record is missing.
func (s *Store) UserContributions(ctx context.Context, user string) (Contributions, error) {
	return s.contributions(ctx, user, `user = ?`, user)
}

func (s *Store) contributions(ctx context.Context, user, where string, args ...any) (Contributions, error) {
	var c Contributions
	args = append([]any{user}, args...)
	rows, err := s.db.QueryContext(ctx, `SELECT `+noteCols+` FROM place_notes WHERE `+where+` ORDER BY id DESC`, args...)
	if c.Notes, err = collectRows(rows, err, scanNote); err != nil {
		return c, err
	}
	rows, err = s.db.QueryContext(ctx, `SELECT `+mediaCols+` FROM place_media WHERE `+where+`
		ORDER BY CASE WHEN note_id IS NULL THEN -rowid ELSE rowid END`, args...) // on a note: in the order they were added
	all, err := collectRows(rows, err, scanMedia)
	if err != nil {
		return c, err
	}
	at := map[int64]int{}
	for i, n := range c.Notes {
		at[n.ID] = i
	}
	c.Media = []Media{}
	for _, m := range all {
		if m.NoteID == nil {
			c.Media = append(c.Media, m)
		} else if i, ok := at[*m.NoteID]; ok {
			c.Notes[i].Media = append(c.Notes[i].Media, m)
		}
	}
	return c, nil
}

// PlaceMark is a place with notes, photos or videos, for the map.
type PlaceMark struct {
	ID    int64   `json:"id"`
	Name  string  `json:"name"`
	Lat   float64 `json:"lat"`
	Lon   float64 `json:"lon"`
	Notes int     `json:"notes"`
	Media int     `json:"media"`
}

// ContributedPlaces returns the places inside b that have something user may see.
func (s *Store) ContributedPlaces(ctx context.Context, user string, b BBox, limit int) ([]PlaceMark, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT p.id, p.name, p.lat, p.lon, sum(c.n), sum(c.m) FROM (
			SELECT place_id, 1 n, 0 m FROM place_notes WHERE private = 0 OR user = ?
			UNION ALL SELECT place_id, 0, 1 FROM place_media WHERE private = 0 OR user = ?
		) c JOIN places p ON p.id = c.place_id
		WHERE p.lat BETWEEN ? AND ? AND p.lon BETWEEN ? AND ? GROUP BY p.id ORDER BY sum(c.n) + sum(c.m) DESC, p.id LIMIT ?`,
		user, user, b.MinLat, b.MaxLat, b.MinLon, b.MaxLon, limit)
	return collectRows(rows, err, func(r scanner) (PlaceMark, error) {
		var p PlaceMark
		return p, r.Scan(&p.ID, &p.Name, &p.Lat, &p.Lon, &p.Notes, &p.Media)
	})
}

// ---------------------------------------------------------------- notes

func (s *Store) AddNote(ctx context.Context, user string, place int64, text string, private Visibility) (Note, error) {
	ts := now()
	// One statement, so two requests at once can't both pass the limit.
	n, err := scanNote(s.db.QueryRowContext(ctx, `INSERT INTO place_notes(place_id, place_key, place_name, user, private, text, created_at, updated_at)
		SELECT id, place_key, name, ?, ?, ?, ?, ? FROM places
		WHERE id = ? AND (SELECT count(*) FROM place_notes WHERE place_id = ? AND user = ?) < ?
		RETURNING `+noteCols, user, bool(private), text, ts, ts, place, place, user, MaxPerPlace, user))
	if errors.Is(err, ErrNotFound) && s.placeExists(ctx, place) {
		err = ErrTooManyHere
	}
	return n, err
}

func (s *Store) placeExists(ctx context.Context, id int64) bool {
	var n int
	s.db.QueryRowContext(ctx, `SELECT count(*) FROM places WHERE id = ?`, id).Scan(&n)
	return n > 0
}

// EditNote changes user's own note; nil keeps a value. Its photos and videos follow its
// visibility. was is the visibility before.
func (s *Store) EditNote(ctx context.Context, user string, id int64, text *string, private *Visibility) (n Note, was Visibility, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return n, was, err
	}
	defer tx.Rollback()
	// Write first: a transaction that starts by reading can fail when another one writes.
	if _, err = tx.ExecContext(ctx, `UPDATE place_notes SET updated_at = ? WHERE id = ? AND user = ?`, now(), id, user); err != nil {
		return n, was, err
	}
	if err = tx.QueryRowContext(ctx, `SELECT private FROM place_notes WHERE id = ? AND user = ?`, id, user).Scan((*bool)(&was)); err != nil {
		return n, was, orNotFound(err)
	}
	if text != nil {
		if _, err = tx.ExecContext(ctx, `UPDATE place_notes SET text = ? WHERE id = ?`, *text, id); err != nil {
			return n, was, err
		}
	}
	if private != nil {
		for _, q := range []string{`UPDATE place_notes SET private = ? WHERE id = ?`, `UPDATE place_media SET private = ? WHERE note_id = ?`,
			`UPDATE media_uploads SET private = ? WHERE note_id = ?`} {
			if _, err = tx.ExecContext(ctx, q, bool(*private), id); err != nil {
				return n, was, err
			}
		}
	}
	if n, err = scanNote(tx.QueryRowContext(ctx, `SELECT `+noteCols+` FROM place_notes WHERE id = ?`, user, id)); err != nil {
		return n, was, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+mediaCols+` FROM place_media WHERE note_id = ? ORDER BY rowid`, user, id)
	if n.Media, err = collectRows(rows, err, scanMedia); err != nil {
		return n, was, err
	}
	return n, was, tx.Commit()
}

// Gone tells who has to hear about a deletion.
type Gone struct {
	PlaceID *int64
	User    string
	Private bool
}

func (s *Store) remove(ctx context.Context, table string, id any, user string, admin bool) (Gone, error) {
	var g Gone
	err := s.db.QueryRowContext(ctx, `DELETE FROM `+table+` WHERE id = ? AND (user = ? OR ?) RETURNING place_id, user, private`, id, user, admin).
		Scan(&g.PlaceID, &g.User, &g.Private)
	return g, orNotFound(err)
}

// DeleteNote deletes a note with its photos and videos: user's own, or anyone's for an admin.
func (s *Store) DeleteNote(ctx context.Context, user string, id int64, admin bool) (Gone, error) {
	return s.remove(ctx, "place_notes", id, user, admin)
}

// ---------------------------------------------------------------- photos and videos

// GetMedia returns a photo or video if user may see it.
func (s *Store) GetMedia(ctx context.Context, user, id string) (Media, error) {
	return scanMedia(s.db.QueryRowContext(ctx, `SELECT `+mediaCols+` FROM place_media WHERE id = ? AND (private = 0 OR user = ?)`, user, id, user))
}

func (s *Store) DeleteMedia(ctx context.Context, user, id string, admin bool) (Gone, error) {
	return s.remove(ctx, "place_media", id, user, admin)
}

// SetThumb records that user's photo or video has a preview picture now.
func (s *Store) SetThumb(ctx context.Context, user, id string) (Media, error) {
	return scanMedia(s.db.QueryRowContext(ctx, `UPDATE place_media SET thumb = 1 WHERE id = ? AND user = ? RETURNING `+mediaCols, id, user, user))
}

type Upload struct {
	ID         string     `json:"id"`
	PlaceID    *int64     `json:"placeId"`
	NoteID     *int64     `json:"noteId"`
	Visibility Visibility `json:"visibility"`
	Size       int64      `json:"size"`
}

const uploadCols = `id, place_id, note_id, private, size`

func scanUpload(r scanner) (Upload, error) {
	var u Upload
	err := r.Scan(&u.ID, &u.PlaceID, &u.NoteID, (*bool)(&u.Visibility), &u.Size)
	return u, orNotFound(err)
}

// AddUpload reserves room for a file of u.Size bytes on u.PlaceID, on user's own note if
// u.NoteID is set (whose visibility it then takes). ErrNotFound: no such place or note.
func (s *Store) AddUpload(ctx context.Context, user string, u Upload, userMax, totalMax int64) (Upload, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return u, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return u, err
	}
	defer tx.Rollback()
	// Insert first and check after: the write lock then keeps other uploads out until the commit.
	u, err = scanUpload(tx.QueryRowContext(ctx, `INSERT INTO media_uploads(id, place_id, place_key, place_name, note_id, user, private, size, touched_at)
		SELECT ?, p.id, p.place_key, p.name, n.id, ?, coalesce(n.private, ?), ?, ?
		FROM places p LEFT JOIN place_notes n ON n.id = ? AND n.user = ? AND n.place_id = p.id
		WHERE p.id = ? AND (n.id IS NOT NULL OR ? IS NULL) RETURNING `+uploadCols,
		hex.EncodeToString(b), user, bool(u.Visibility), u.Size, time.Now().Unix(), u.NoteID, user, u.PlaceID, u.NoteID))
	if err != nil {
		return u, err
	}
	var open, here int
	var mine, total int64
	if err := tx.QueryRowContext(ctx, `SELECT
		(SELECT count(*) FROM media_uploads WHERE user = ?1),
		(SELECT count(*) FROM media_uploads WHERE user = ?1 AND place_id = ?2) + (SELECT count(*) FROM place_media WHERE user = ?1 AND place_id = ?2),
		(SELECT coalesce(sum(size), 0) FROM media_uploads WHERE user = ?1) + (SELECT coalesce(sum(bytes), 0) FROM place_media WHERE user = ?1),
		(SELECT coalesce(sum(size), 0) FROM media_uploads) + (SELECT coalesce(sum(bytes), 0) FROM place_media)`, user, u.PlaceID).
		Scan(&open, &here, &mine, &total); err != nil {
		return u, err
	}
	switch {
	case open > maxOpenUploads:
		return u, ErrOpenUploads
	case here > MaxPerPlace:
		return u, ErrTooManyHere
	case mine > userMax:
		return u, ErrUserQuota
	case total > totalMax:
		return u, ErrServerQuota
	}
	return u, tx.Commit()
}

func (s *Store) GetUpload(ctx context.Context, user, id string) (Upload, error) {
	return scanUpload(s.db.QueryRowContext(ctx, `SELECT `+uploadCols+` FROM media_uploads WHERE id = ? AND user = ?`, id, user))
}

func (s *Store) TouchUpload(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `UPDATE media_uploads SET touched_at = ? WHERE id = ?`, time.Now().Unix(), id)
	return err
}

func (s *Store) DeleteUpload(ctx context.Context, user, id string) error {
	_, err := s.remove(ctx, "media_uploads", id, user, false)
	return err
}

// StaleUploads lists unfinished uploads that got no data since the given time.
func (s *Store) StaleUploads(ctx context.Context, since time.Time) (ids, users []string, err error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, user FROM media_uploads WHERE touched_at < ?`, since.Unix())
	_, err = collectRows(rows, err, func(r scanner) (struct{}, error) {
		var id, user string
		err := r.Scan(&id, &user)
		ids, users = append(ids, id), append(users, user)
		return struct{}{}, err
	})
	return ids, users, err
}

// FinishUpload turns an upload into a photo or video. m gives its type and sizes.
func (s *Store) FinishUpload(ctx context.Context, user, id string, m Media) (Media, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return m, err
	}
	defer tx.Rollback()
	m, err = scanMedia(tx.QueryRowContext(ctx, `INSERT INTO place_media(id, place_id, place_key, place_name, note_id, user, private, type, width, height, thumb, bytes, created_at)
		SELECT id, place_id, place_key, place_name, note_id, user, private, ?, ?, ?, ?, ?, ? FROM media_uploads WHERE id = ? AND user = ?
		RETURNING `+mediaCols, m.Type, m.Width, m.Height, m.HasThumb, m.Bytes, now(), id, user, user))
	if err != nil {
		return m, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM media_uploads WHERE id = ?`, id); err != nil {
		return m, err
	}
	return m, tx.Commit()
}

// Trash lists the ids whose files have to go. keep says the photo or video exists and
// only the files of its upload are to be removed.
func (s *Store) Trash(ctx context.Context) (map[string]bool, error) {
	out := map[string]bool{}
	rows, err := s.db.QueryContext(ctx, `SELECT id, EXISTS (SELECT 1 FROM place_media m WHERE m.id = t.id) FROM media_trash t`)
	_, err = collectRows(rows, err, func(r scanner) (struct{}, error) {
		var id string
		var keep bool
		err := r.Scan(&id, &keep)
		out[id] = keep
		return struct{}{}, err
	})
	return out, err
}

// Untrash takes an id off the list, unless its photo or video was deleted since Trash said keep.
func (s *Store) Untrash(ctx context.Context, id string, keep bool) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM media_trash WHERE id = ? AND EXISTS (SELECT 1 FROM place_media WHERE id = ?) = ?`, id, id, keep)
	return err
}
