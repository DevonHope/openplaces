package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
)

// Lists of places that each person keeps for themselves: where they live and work, want to
// go, have been, and anything else. Only their owner can see them, so every query here
// asks for the user.
//
// An item is a place or just a point with an address, as most homes are. Like a note
// (contrib.go), it outlives the place record: place_key, place_name and the position are
// kept, and the trigger list_place_back links it again.
const listSchema = `
CREATE TABLE IF NOT EXISTS lists (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	user TEXT NOT NULL,
	kind TEXT NOT NULL, -- home, work, want or been: everybody has one of each; else custom
	name TEXT NOT NULL COLLATE NOCASE, icon TEXT NOT NULL,
	created_at TEXT NOT NULL,
	UNIQUE (user, name)
);
CREATE UNIQUE INDEX IF NOT EXISTS lists_kind ON lists(user, kind) WHERE kind <> 'custom';
CREATE TABLE IF NOT EXISTS list_items (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	list_id INTEGER NOT NULL REFERENCES lists(id) ON DELETE CASCADE,
	place_id INTEGER REFERENCES places(id) ON DELETE SET NULL,
	place_key TEXT, place_name TEXT, -- NULL for a point
	name TEXT, -- what the owner calls it; NULL: as the place is called
	address TEXT, lat REAL NOT NULL, lon REAL NOT NULL,
	note TEXT NOT NULL, date TEXT, created_at TEXT NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS list_items_place ON list_items(list_id, place_id) WHERE place_id IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS list_items_point ON list_items(list_id, lat, lon) WHERE place_key IS NULL;
CREATE INDEX IF NOT EXISTS list_items_of ON list_items(place_id);
CREATE INDEX IF NOT EXISTS list_items_lost ON list_items(place_key) WHERE place_id IS NULL;
CREATE TRIGGER IF NOT EXISTS list_place_back AFTER INSERT ON places BEGIN
	UPDATE OR IGNORE list_items SET place_id = new.id WHERE place_id IS NULL AND place_key = new.place_key;
END;
`

func (s *Store) migrateLists() error {
	_, err := s.db.Exec(listSchema)
	return err
}

const (
	MaxLists     = 100  // per person
	MaxListItems = 5000 // per person, on all lists
)

var (
	ErrListName     = errors.New("you already have a list with that name")
	ErrTooManyLists = errors.New("you have reached the limit of 100 lists")
	ErrListsFull    = errors.New("you have reached the limit of 5000 saved places")
	ErrListed       = errors.New("this is on that list already")
	ErrFixedList    = errors.New("this list can't be deleted; remove what is on it instead")
)

type List struct {
	ID        int64      `json:"id"`
	Kind      string     `json:"kind"`
	Name      string     `json:"name"`
	Icon      string     `json:"icon"`
	CreatedAt string     `json:"createdAt"`
	Items     []ListItem `json:"items"` // newest first
}

type ListItem struct {
	ID        int64   `json:"id"`
	ListID    int64   `json:"listId"`
	PlaceID   *int64  `json:"placeId"`   // null for a point, and while the place's record is missing
	PlaceName *string `json:"placeName"` // null for a point
	Name      string  `json:"name"`
	Category  *string `json:"category"`
	Address   *string `json:"address"`
	Lat       float64 `json:"lat"`
	Lon       float64 `json:"lon"`
	Note      string  `json:"note"`
	Date      *string `json:"date"`
	AddedAt   string  `json:"addedAt"`
}

// ownLists makes the lists that everybody has, the first time somebody asks.
func (s *Store) ownLists(ctx context.Context, user string) error {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM lists WHERE user = ? AND kind <> 'custom'`, user).Scan(&n); err != nil || n == 4 {
		return err
	}
	ts := now()
	_, err := s.db.ExecContext(ctx, `INSERT OR IGNORE INTO lists(user, kind, name, icon, created_at) VALUES
		(?1,'home','Homes','🏠',?2), (?1,'work','Work places','💼',?2), (?1,'want','Want to go','🚩',?2), (?1,'been','Been there','✅',?2)`, user, ts)
	return err
}

const listOrder = `CASE kind WHEN 'home' THEN 0 WHEN 'work' THEN 1 WHEN 'want' THEN 2 WHEN 'been' THEN 3 ELSE 4 END, name`

const listItems = `SELECT i.id, i.list_id, i.place_id, coalesce(p.name, i.place_name), coalesce(i.name, p.name, i.place_name),
	p.category, coalesce(p.address, i.address), coalesce(p.lat, i.lat), coalesce(p.lon, i.lon), i.note, i.date, i.created_at
	FROM list_items i JOIN lists l ON l.id = i.list_id LEFT JOIN places p ON p.id = i.place_id WHERE l.user = ? `

func scanItem(r scanner) (ListItem, error) {
	var i ListItem
	err := r.Scan(&i.ID, &i.ListID, &i.PlaceID, &i.PlaceName, &i.Name, &i.Category, &i.Address, &i.Lat, &i.Lon, &i.Note, &i.Date, &i.AddedAt)
	return i, orNotFound(err)
}

func scanList(r scanner) (List, error) {
	l := List{Items: []ListItem{}}
	return l, orNotFound(r.Scan(&l.ID, &l.Kind, &l.Name, &l.Icon, &l.CreatedAt))
}

// Lists returns all of user's lists with everything on them.
func (s *Store) Lists(ctx context.Context, user string) ([]List, error) {
	if err := s.ownLists(ctx, user); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, kind, name, icon, created_at FROM lists WHERE user = ? ORDER BY `+listOrder, user)
	lists, err := collectRows(rows, err, scanList)
	if err != nil {
		return nil, err
	}
	at := map[int64]int{}
	for i, l := range lists {
		at[l.ID] = i
	}
	rows, err = s.db.QueryContext(ctx, listItems+`ORDER BY i.id DESC`, user)
	items, err := collectRows(rows, err, scanItem)
	if err != nil {
		return nil, err
	}
	for _, it := range items {
		if i, ok := at[it.ListID]; ok {
			lists[i].Items = append(lists[i].Items, it)
		}
	}
	return lists, nil
}

func unique(err, as error) error {
	if err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed") {
		return as
	}
	return err
}

// AddList makes a new, empty list.
func (s *Store) AddList(ctx context.Context, user, name, icon string) (List, error) {
	if err := s.ownLists(ctx, user); err != nil { // so that nobody takes their names
		return List{}, err
	}
	l, err := scanList(s.db.QueryRowContext(ctx, `INSERT INTO lists(user, kind, name, icon, created_at)
		SELECT ?1, 'custom', ?2, ?3, ?4 WHERE (SELECT count(*) FROM lists WHERE user = ?1) < ?5
		RETURNING id, kind, name, icon, created_at`, user, name, icon, now(), MaxLists))
	if errors.Is(err, ErrNotFound) {
		err = ErrTooManyLists
	}
	return l, unique(err, ErrListName)
}

// EditList changes a name or icon; nil keeps it.
func (s *Store) EditList(ctx context.Context, user string, id int64, name, icon *string) error {
	r, err := s.db.ExecContext(ctx, `UPDATE lists SET name = coalesce(?, name), icon = coalesce(?, icon) WHERE id = ? AND user = ?`, name, icon, id, user)
	return changedOne(r, unique(err, ErrListName))
}

// DeleteList removes one of user's own making, with everything on it.
func (s *Store) DeleteList(ctx context.Context, user string, id int64) error {
	r, err := s.db.ExecContext(ctx, `DELETE FROM lists WHERE id = ? AND user = ? AND kind = 'custom'`, id, user)
	if err = changedOne(r, err); errors.Is(err, ErrNotFound) {
		var n int
		if s.db.QueryRowContext(ctx, `SELECT count(*) FROM lists WHERE id = ? AND user = ?`, id, user).Scan(&n); n > 0 {
			return ErrFixedList
		}
	}
	return err
}

func changedOne(r sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := r.RowsAffected(); err != nil || n > 0 {
		return err
	}
	return ErrNotFound
}

// AddItem puts a place (it.PlaceID) or a point on one of user's lists.
func (s *Store) AddItem(ctx context.Context, user string, list int64, it ListItem) (ListItem, error) {
	var name *string
	if it.Name != "" {
		name = &it.Name
	}
	// One statement, so two requests at once can't both pass the limit.
	const room = ` WHERE EXISTS (SELECT 1 FROM lists WHERE id = ?1 AND user = ?2)
		AND (SELECT count(*) FROM list_items i JOIN lists l ON l.id = i.list_id WHERE l.user = ?2) < ?3 `
	const into = `INSERT INTO list_items(list_id, name, note, date, created_at, place_id, place_key, place_name, address, lat, lon) `
	args := []any{list, user, MaxListItems, name, it.Note, it.Date, now()}
	var id int64
	var err error
	if it.PlaceID != nil {
		err = s.db.QueryRowContext(ctx, into+`SELECT ?1, nullif(?4, p.name), ?5, ?6, ?7, p.id, p.place_key, p.name, p.address, p.lat, p.lon FROM places p`+room+`AND p.id = ?8 RETURNING id`,
			append(args, *it.PlaceID)...).Scan(&id)
	} else {
		err = s.db.QueryRowContext(ctx, into+`SELECT ?1, ?4, ?5, ?6, ?7, NULL, NULL, NULL, ?8, ?9, ?10`+room+`RETURNING id`,
			append(args, it.Address, it.Lat, it.Lon)...).Scan(&id)
	}
	if err = unique(orNotFound(err), ErrListed); errors.Is(err, ErrNotFound) {
		var n int
		if s.db.QueryRowContext(ctx, `SELECT count(*) FROM list_items i JOIN lists l ON l.id = i.list_id WHERE l.user = ?`, user).Scan(&n); n >= MaxListItems {
			err = ErrListsFull
		}
	}
	if err != nil {
		return ListItem{}, err
	}
	return s.item(ctx, user, id)
}

func (s *Store) item(ctx context.Context, user string, id int64) (ListItem, error) {
	return scanItem(s.db.QueryRowContext(ctx, listItems+`AND i.id = ?`, user, id))
}

// ItemChange says what to change about an item; nil keeps it. An empty name goes back to
// the place's own, an empty date removes it.
type ItemChange struct {
	Name, Note, Date *string
	ListID           *int64
}

// EditItem changes or moves one of user's items.
func (s *Store) EditItem(ctx context.Context, user string, id int64, c ItemChange) (ListItem, error) {
	const mine = `(SELECT id FROM lists WHERE user = ?1)`
	r, err := s.db.ExecContext(ctx, `UPDATE list_items SET
			name = CASE WHEN ?3 IS NULL OR ?3 = '' AND place_name IS NULL THEN name ELSE nullif(nullif(?3, ''), place_name) END,
			note = coalesce(?4, note), date = CASE WHEN ?5 IS NULL THEN date ELSE nullif(?5, '') END, list_id = coalesce(?6, list_id)
		WHERE id = ?2 AND list_id IN `+mine+` AND (?6 IS NULL OR ?6 IN `+mine+`)`, user, id, c.Name, c.Note, c.Date, c.ListID)
	if err = changedOne(r, unique(err, ErrListed)); err != nil {
		return ListItem{}, err
	}
	return s.item(ctx, user, id)
}

func (s *Store) DeleteItem(ctx context.Context, user string, id int64) error {
	r, err := s.db.ExecContext(ctx, `DELETE FROM list_items WHERE id = ? AND list_id IN (SELECT id FROM lists WHERE user = ?)`, id, user)
	return changedOne(r, err)
}
