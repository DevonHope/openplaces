package store

// The JSON shapes here are the public API (docs/API.md). Pointers and nil slices
// encode "unknown" as null; normalise empty strings to nil before storing.

type Summary struct {
	ID          int64    `json:"id"`
	Name        string   `json:"name"`
	Category    *string  `json:"category"`
	Lat         float64  `json:"lat"`
	Lon         float64  `json:"lon"`
	Address     *string  `json:"address"`
	Rating      *float64 `json:"rating"`
	ReviewCount int      `json:"reviewCount"`
	PriceRange  *string  `json:"priceRange"`
	Thumbnail   *string  `json:"thumbnail"`
	Prominence  int      `json:"prominence"` // how well known, on the scale of review counts
	Sources     []string `json:"sources"`    // google, osm or both
	OSMPlaceID  *int64   `json:"osmPlaceId"` // id of the OSM place that this one absorbed
}

type Detail struct {
	Categories       []string       `json:"categories"`
	Phone            *string        `json:"phone"`
	Website          *string        `json:"website"`
	PlusCode         *string        `json:"plusCode"`
	Timezone         *string        `json:"timezone"`
	Status           *string        `json:"status"`
	Description      *string        `json:"description"`
	Hours            []DayHours     `json:"hours"`
	CompleteAddress  *Address       `json:"completeAddress"`
	About            []AboutGroup   `json:"about"`
	ReviewsPerRating map[string]int `json:"reviewsPerRating"`
	Reviews          []Review       `json:"reviews"`
	Images           []Image        `json:"images"`
	Links            Links          `json:"links"`
	Owner            *Owner         `json:"owner"`
	Emails           []string       `json:"emails"`
}

type Place struct {
	Summary
	Detail
	UpdatedAt string   `json:"updatedAt"`
	OSM       *OSMInfo `json:"osm"`
}

type DayHours struct {
	Day   string   `json:"day"`
	Hours []string `json:"hours"`
}

type Address struct {
	Street     string `json:"street,omitempty"`
	City       string `json:"city,omitempty"`
	PostalCode string `json:"postalCode,omitempty"`
	State      string `json:"state,omitempty"`
	Country    string `json:"country,omitempty"`
	Borough    string `json:"borough,omitempty"`
}

type AboutGroup struct {
	ID      string        `json:"id"`
	Name    string        `json:"name"`
	Options []AboutOption `json:"options"`
}

type AboutOption struct {
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
}

type Review struct {
	Author      string   `json:"author"`
	AuthorPhoto *string  `json:"authorPhoto"`
	AuthorURL   *string  `json:"authorUrl"`
	Rating      float64  `json:"rating"`
	When        *string  `json:"when"`
	PublishedAt *string  `json:"publishedAt"`
	Text        string   `json:"text"`
	Images      []string `json:"images"`
}

type Image struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

type Links struct {
	Source       *string    `json:"source"`
	Menu         *string    `json:"menu"`
	Reservations []LinkItem `json:"reservations"`
	OrderOnline  []LinkItem `json:"orderOnline"`
}

type LinkItem struct {
	Source string `json:"source"`
	URL    string `json:"url"`
}

type Owner struct {
	Name string  `json:"name"`
	URL  *string `json:"url"`
}

type Category struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// Merge fills fields that are empty in d from old, so a lighter re-scrape (fast
// mode has no reviews or owner) never wipes what a detailed scrape found.
func (d *Detail) Merge(old Detail) {
	if len(d.Categories) == 0 {
		d.Categories = old.Categories
	}
	str := func(n **string, o *string) {
		if *n == nil {
			*n = o
		}
	}
	str(&d.Phone, old.Phone)
	str(&d.Website, old.Website)
	str(&d.PlusCode, old.PlusCode)
	str(&d.Timezone, old.Timezone)
	str(&d.Status, old.Status)
	str(&d.Description, old.Description)
	str(&d.Links.Source, old.Links.Source)
	str(&d.Links.Menu, old.Links.Menu)
	if len(d.Hours) == 0 {
		d.Hours = old.Hours
	}
	if d.CompleteAddress == nil {
		d.CompleteAddress = old.CompleteAddress
	}
	if len(d.About) == 0 {
		d.About = old.About
	}
	if len(d.ReviewsPerRating) == 0 {
		d.ReviewsPerRating = old.ReviewsPerRating
	}
	if len(d.Reviews) == 0 {
		d.Reviews = old.Reviews
	}
	if len(d.Images) == 0 {
		d.Images = old.Images
	}
	if len(d.Links.Reservations) == 0 {
		d.Links.Reservations = old.Links.Reservations
	}
	if len(d.Links.OrderOnline) == 0 {
		d.Links.OrderOnline = old.Links.OrderOnline
	}
	if d.Owner == nil {
		d.Owner = old.Owner
	}
	if len(d.Emails) == 0 {
		d.Emails = old.Emails
	}
}

// Merge fills empty summary fields from old (ID, name and position always come from s).
func (s *Summary) Merge(old Summary) {
	if s.Category == nil {
		s.Category = old.Category
	}
	if s.Address == nil {
		s.Address = old.Address
	}
	if s.Rating == nil {
		s.Rating = old.Rating
	}
	if s.ReviewCount == 0 {
		s.ReviewCount = old.ReviewCount
	}
	if s.PriceRange == nil {
		s.PriceRange = old.PriceRange
	}
	if s.Thumbnail == nil {
		s.Thumbnail = old.Thumbnail
	}
}
