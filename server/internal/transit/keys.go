package transit

import (
	"context"
	"errors"
	"slices"
	"time"

	"openplaces/internal/store"
)

// KeyWanted is a key that live data needs: the name of its setting, and the agencies it is for.
type KeyWanted struct {
	Name  string
	Feeds []store.TransitFeed
}

// KeysWanted lists the keys in the live addresses of all feeds.
func (s *Service) KeysWanted(ctx context.Context) ([]KeyWanted, error) {
	feeds, err := s.st.TransitFeeds(ctx)
	if err != nil {
		return nil, err
	}
	var out []KeyWanted
	for _, f := range feeds {
		var names []string
		for _, u := range f.Realtime {
			names = append(names, ParseAddress(u).Keys()...)
		}
		slices.Sort(names)
		for _, n := range slices.Compact(names) {
			i := slices.IndexFunc(out, func(k KeyWanted) bool { return k.Name == n })
			if i < 0 {
				i = len(out)
				out = append(out, KeyWanted{Name: n})
			}
			out[i].Feeds = append(out[i].Feeds, f)
		}
	}
	return out, nil
}

// TryKey asks every address that needs the key once. It fails only if none answers: a new key
// may be good for one agency and not for another.
func (s *Service) TryKey(ctx context.Context, w KeyWanted, value string) error {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	setting := func(ctx context.Context, name string) (string, error) {
		if name == w.Name {
			return value, nil
		}
		return s.st.Setting(ctx, name)
	}
	why := errors.New("there is no timetable to try it with")
	for _, f := range w.Feeds {
		data, err := (&Keeper{Store: s.st, Dir: s.dir}).Open(f)
		if err != nil {
			why = err
			continue
		}
		for _, u := range f.Realtime {
			if a := ParseAddress(u); slices.Contains(a.Keys(), w.Name) {
				if _, err = a.Try(ctx, s.fetch, data, setting); err == nil {
					data.Close()
					return nil
				}
				why = err
			}
		}
		data.Close()
	}
	return why
}
