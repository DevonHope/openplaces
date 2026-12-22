package store

import (
	"context"
	"database/sql"
	"errors"
	"math"
)

// Door is where one goes to get to p. An airport's own position is out on the airfield, where
// no road or stop is near, so its main terminal stands for it.
func (s *Store) Door(ctx context.Context, p Place) (lat, lon float64, err error) {
	if deref(p.Category) != "Airport" {
		return p.Lat, p.Lon, nil
	}
	const km = 4.0
	dLat := km / 111.2
	dLon := dLat / math.Max(0.05, cosDeg(p.Lat))
	err = s.db.QueryRowContext(ctx, `SELECT lat, lon FROM places WHERE category = 'Airport terminal'
		AND lat BETWEEN ?1-?3 AND ?1+?3 AND lon BETWEEN ?2-?4 AND ?2+?4
		ORDER BY max(review_count, prominence) DESC, abs(lat-?1) + abs(lon-?2) LIMIT 1`, p.Lat, p.Lon, dLat, dLon).Scan(&lat, &lon)
	if errors.Is(err, sql.ErrNoRows) {
		return p.Lat, p.Lon, nil
	}
	return lat, lon, err
}
