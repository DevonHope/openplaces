package osm

import (
	"math"
	"strings"
)

// Group says roughly what something is. Two things can only be the same place when
// they share a group.
type Group uint32

const (
	Food Group = 1 << iota
	Shop
	Mall
	Health
	Money
	Lodging
	School
	Worship
	Nature
	Water
	Sport
	Culture
	Civic
	Transport
	Auto
	Service
	Office
	Parking
	Residence
	Cash
)

// Kind is what a set of tags stands for.
type Kind struct {
	Category string // in the words the other places use
	Group    Group
	Weight   int // how well known a place like this usually is, on the scale of review counts
}

type rule struct {
	key, value string // value "*" matches any other
	Kind
	unnamed bool // worth showing without a name of its own
}

// The first rule that fits wins, so the more telling ones come first. What is not
// listed (benches, bins, lamp posts, letter boxes) is not imported.
var rules = []rule{
	{"amenity", "townhall", Kind{"City hall", Civic, 4000}, false},
	{"amenity", "courthouse", Kind{"Courthouse", Civic, 400}, false},
	{"office", "government", Kind{"Government office", Civic | Office, 100}, false},
	{"government", "*", Kind{"Government office", Civic | Office, 100}, false},
	{"office", "diplomatic", Kind{"Embassy", Civic, 60}, false},
	{"amenity", "embassy", Kind{"Embassy", Civic, 60}, false},
	{"amenity", "police", Kind{"Police station", Civic, 150}, true},
	{"amenity", "fire_station", Kind{"Fire station", Civic, 40}, true},
	{"emergency", "ambulance_station", Kind{"Ambulance station", Civic | Health, 20}, false},
	{"amenity", "post_office", Kind{"Post office", Civic | Service, 60}, true},
	{"amenity", "library", Kind{"Library", Culture, 200}, true},
	{"amenity", "community_centre", Kind{"Community center", Culture | Sport | Civic, 120}, false},
	{"amenity", "social_centre", Kind{"Social club", Culture, 20}, false},
	{"amenity", "social_facility", Kind{"Social services organization", Civic | Health | Service | Office, 15}, false},
	{"amenity", "public_building", Kind{"Government office", Civic | Office, 60}, false},

	{"amenity", "hospital", Kind{"Hospital", Health, 1500}, false},
	{"amenity", "clinic", Kind{"Medical clinic", Health, 30}, false},
	{"amenity", "doctors", Kind{"Doctor", Health, 10}, false},
	{"amenity", "dentist", Kind{"Dentist", Health, 10}, false},
	{"amenity", "pharmacy", Kind{"Pharmacy", Health, 30}, false},
	{"amenity", "veterinary", Kind{"Veterinarian", Health, 25}, false},
	{"amenity", "nursing_home", Kind{"Nursing home", Health | Residence, 15}, false},
	{"healthcare", "hospital", Kind{"Hospital", Health, 1500}, false},
	{"healthcare", "pharmacy", Kind{"Pharmacy", Health, 30}, false},
	{"healthcare", "dentist", Kind{"Dentist", Health, 10}, false},
	{"healthcare", "physiotherapist", Kind{"Physical therapist", Health, 8}, false},
	{"healthcare", "optometrist", Kind{"Optometrist", Health | Shop, 10}, false},
	{"healthcare", "laboratory", Kind{"Medical laboratory", Health, 10}, false},
	{"healthcare", "*", Kind{"Medical clinic", Health, 8}, false},

	{"amenity", "university", Kind{"University", School, 2500}, false},
	{"amenity", "college", Kind{"College", School, 800}, false},
	{"amenity", "school", Kind{"School", School, 40}, false},
	{"amenity", "kindergarten", Kind{"Preschool", School, 10}, false},
	{"amenity", "childcare", Kind{"Day care center", School, 8}, false},
	{"amenity", "language_school", Kind{"Language school", School, 10}, false},
	{"amenity", "music_school", Kind{"Music school", School, 8}, false},
	{"amenity", "driving_school", Kind{"Driving school", School | Service, 8}, false},
	{"amenity", "prep_school", Kind{"Tutoring service", School, 6}, false},

	{"amenity", "restaurant", Kind{"Restaurant", Food, 40}, false},
	{"amenity", "fast_food", Kind{"Fast food restaurant", Food, 30}, false},
	{"amenity", "cafe", Kind{"Cafe", Food, 30}, false},
	{"amenity", "bar", Kind{"Bar", Food, 30}, false},
	{"amenity", "pub", Kind{"Pub", Food, 40}, false},
	{"amenity", "biergarten", Kind{"Beer garden", Food, 40}, false},
	{"amenity", "ice_cream", Kind{"Ice cream shop", Food, 25}, false},
	{"amenity", "food_court", Kind{"Food court", Food, 40}, false},
	{"amenity", "nightclub", Kind{"Night club", Food | Culture, 40}, false},

	{"tourism", "museum", Kind{"Museum", Culture, 500}, false},
	{"tourism", "gallery", Kind{"Art gallery", Culture | Shop, 60}, false},
	{"tourism", "zoo", Kind{"Zoo", Culture | Nature, 2000}, false},
	{"tourism", "aquarium", Kind{"Aquarium", Culture, 2000}, false},
	{"tourism", "theme_park", Kind{"Theme park", Culture | Sport, 2000}, false},
	{"tourism", "viewpoint", Kind{"Scenic spot", Culture | Nature, 60}, false},
	{"tourism", "hotel", Kind{"Hotel", Lodging, 300}, false},
	{"tourism", "motel", Kind{"Motel", Lodging, 60}, false},
	{"tourism", "hostel", Kind{"Hostel", Lodging, 80}, false},
	{"tourism", "guest_house", Kind{"Guest house", Lodging, 20}, false},
	{"tourism", "camp_site", Kind{"Campground", Lodging | Nature, 100}, false},
	{"tourism", "artwork", Kind{"Sculpture", Culture, 5}, false},

	{"amenity", "theatre", Kind{"Performing arts theater", Culture, 300}, false},
	{"amenity", "cinema", Kind{"Movie theater", Culture, 300}, false},
	{"amenity", "arts_centre", Kind{"Cultural center", Culture, 80}, false},
	{"amenity", "music_venue", Kind{"Live music venue", Culture | Food, 80}, false},
	{"amenity", "events_venue", Kind{"Event venue", Culture | Food | Service, 40}, false},
	{"amenity", "conference_centre", Kind{"Convention center", Culture | Service, 300}, false},
	{"amenity", "casino", Kind{"Casino", Culture, 300}, false},
	{"amenity", "studio", Kind{"Recording studio", Culture | Service | Office, 10}, false},
	{"amenity", "planetarium", Kind{"Planetarium", Culture, 200}, false},
	{"amenity", "place_of_worship", Kind{"Place of worship", Worship, 20}, false},
	{"amenity", "monastery", Kind{"Monastery", Worship, 20}, false},

	{"amenity", "bank", Kind{"Bank", Money, 20}, false},
	{"amenity", "atm", Kind{"ATM", Cash, 1}, false},
	{"amenity", "bureau_de_change", Kind{"Currency exchange service", Money, 10}, false},
	{"amenity", "money_transfer", Kind{"Money transfer service", Money, 8}, false},
	{"amenity", "payment_centre", Kind{"Money transfer service", Money, 5}, false},

	{"amenity", "marketplace", Kind{"Market", Mall, 300}, false},
	{"amenity", "fuel", Kind{"Gas station", Auto, 40}, true},
	{"amenity", "charging_station", Kind{"Electric vehicle charging station", Auto, 3}, false},
	{"amenity", "car_wash", Kind{"Car wash", Auto, 15}, true},
	{"amenity", "car_rental", Kind{"Car rental agency", Auto, 20}, false},
	{"amenity", "car_sharing", Kind{"Car sharing location", Auto, 1}, false},
	{"amenity", "vehicle_inspection", Kind{"Vehicle inspection", Auto, 5}, false},
	{"amenity", "bicycle_rental", Kind{"Bicycle rental service", Transport, 2}, false},
	{"amenity", "boat_rental", Kind{"Boat rental service", Transport | Water, 20}, false},
	{"amenity", "parking", Kind{"Parking lot", Parking, 3}, false},
	{"amenity", "bus_station", Kind{"Bus station", Transport, 600}, false},
	{"amenity", "ferry_terminal", Kind{"Ferry terminal", Transport, 400}, false},
	{"amenity", "crematorium", Kind{"Crematorium", Service, 10}, false},
	{"amenity", "funeral_directors", Kind{"Funeral home", Service, 10}, false},
	{"amenity", "grave_yard", Kind{"Cemetery", Nature | Worship, 10}, false},
	{"amenity", "coworking_space", Kind{"Coworking space", Office, 15}, false},
	{"amenity", "animal_shelter", Kind{"Animal shelter", Service, 30}, false},
	{"amenity", "recycling", Kind{"Recycling center", Service, 5}, false},
	{"amenity", "toilets", Kind{"Public toilet", Service, 2}, true},
	{"amenity", "shower", Kind{"Public shower", Service, 1}, true},
	{"amenity", "drinking_water", Kind{"Drinking water", Service, 1}, true},
	{"amenity", "fountain", Kind{"Fountain", Culture | Nature, 10}, false},

	{"railway", "station", Kind{"Train station", Transport, 800}, false},
	{"aeroway", "aerodrome", Kind{"Airport", Transport, 1000}, false},
	{"aeroway", "terminal", Kind{"Airport terminal", Transport, 600}, false},

	{"shop", "mall", Kind{"Shopping mall", Mall, 600}, false},
	{"shop", "supermarket", Kind{"Supermarket", Shop, 80}, false},
	{"shop", "convenience", Kind{"Convenience store", Shop, 8}, false},
	{"shop", "department_store", Kind{"Department store", Shop, 150}, false},
	{"shop", "variety_store", Kind{"Dollar store", Shop, 20}, false},
	{"shop", "general", Kind{"General store", Shop, 10}, false},
	{"shop", "bakery", Kind{"Bakery", Food | Shop, 25}, false},
	{"shop", "pastry", Kind{"Pastry shop", Food | Shop, 25}, false},
	{"shop", "confectionery", Kind{"Candy store", Food | Shop, 15}, false},
	{"shop", "chocolate", Kind{"Chocolate shop", Food | Shop, 15}, false},
	{"shop", "coffee", Kind{"Coffee store", Food | Shop, 20}, false},
	{"shop", "tea", Kind{"Tea store", Food | Shop, 15}, false},
	{"shop", "deli", Kind{"Deli", Food | Shop, 20}, false},
	{"shop", "butcher", Kind{"Butcher shop", Food | Shop, 15}, false},
	{"shop", "seafood", Kind{"Seafood market", Food | Shop, 15}, false},
	{"shop", "cheese", Kind{"Cheese shop", Food | Shop, 15}, false},
	{"shop", "greengrocer", Kind{"Fruit and vegetable store", Food | Shop, 15}, false},
	{"shop", "farm", Kind{"Farm shop", Food | Shop, 20}, false},
	{"shop", "health_food", Kind{"Health food store", Shop | Health | Food, 12}, false},
	{"shop", "alcohol", Kind{"Liquor store", Shop, 25}, false},
	{"shop", "wine", Kind{"Wine store", Shop, 20}, false},
	{"shop", "beverages", Kind{"Beverage distributor", Shop, 8}, false},
	{"shop", "clothes", Kind{"Clothing store", Shop, 15}, false},
	{"shop", "boutique", Kind{"Boutique", Shop, 8}, false},
	{"shop", "shoes", Kind{"Shoe store", Shop, 15}, false},
	{"shop", "jewelry", Kind{"Jewelry store", Shop, 8}, false},
	{"shop", "watches", Kind{"Watch store", Shop, 8}, false},
	{"shop", "bag", Kind{"Luggage store", Shop, 8}, false},
	{"shop", "fashion_accessories", Kind{"Fashion accessories store", Shop, 6}, false},
	{"shop", "fabric", Kind{"Fabric store", Shop, 8}, false},
	{"shop", "optician", Kind{"Optician", Shop | Health, 10}, false},
	{"shop", "hearing_aids", Kind{"Hearing aid store", Shop | Health, 5}, false},
	{"shop", "medical_supply", Kind{"Medical supply store", Shop | Health, 6}, false},
	{"shop", "chemist", Kind{"Drug store", Shop | Health, 25}, false},
	{"shop", "cosmetics", Kind{"Cosmetics store", Shop | Service, 12}, false},
	{"shop", "perfumery", Kind{"Perfume store", Shop, 8}, false},
	{"shop", "beauty", Kind{"Beauty salon", Service | Health, 8}, false},
	{"shop", "hairdresser", Kind{"Hair salon", Service, 8}, false},
	{"shop", "massage", Kind{"Massage therapist", Service | Health, 6}, false},
	{"shop", "tattoo", Kind{"Tattoo shop", Service, 10}, false},
	{"shop", "laundry", Kind{"Laundromat", Service, 6}, false},
	{"shop", "dry_cleaning", Kind{"Dry cleaner", Service, 6}, false},
	{"shop", "tailor", Kind{"Tailor", Service | Shop, 5}, false},
	{"shop", "florist", Kind{"Florist", Shop, 12}, false},
	{"shop", "garden_centre", Kind{"Garden center", Shop, 40}, false},
	{"shop", "furniture", Kind{"Furniture store", Shop, 20}, false},
	{"shop", "bed", Kind{"Mattress store", Shop, 8}, false},
	{"shop", "houseware", Kind{"Home goods store", Shop, 12}, false},
	{"shop", "interior_decoration", Kind{"Home goods store", Shop, 8}, false},
	{"shop", "kitchen", Kind{"Kitchen supply store", Shop, 6}, false},
	{"shop", "carpet", Kind{"Carpet store", Shop, 6}, false},
	{"shop", "flooring", Kind{"Flooring store", Shop, 6}, false},
	{"shop", "tiles", Kind{"Tile store", Shop, 6}, false},
	{"shop", "lighting", Kind{"Lighting store", Shop, 6}, false},
	{"shop", "doityourself", Kind{"Home improvement store", Shop, 80}, false},
	{"shop", "hardware", Kind{"Hardware store", Shop, 25}, false},
	{"shop", "paint", Kind{"Paint store", Shop, 8}, false},
	{"shop", "trade", Kind{"Building materials supplier", Shop, 6}, false},
	{"shop", "electronics", Kind{"Electronics store", Shop, 20}, false},
	{"shop", "computer", Kind{"Computer store", Shop | Service, 12}, false},
	{"shop", "mobile_phone", Kind{"Cell phone store", Shop | Service, 8}, false},
	{"shop", "appliance", Kind{"Appliance store", Shop, 10}, false},
	{"shop", "camera", Kind{"Camera store", Shop, 12}, false},
	{"shop", "photo", Kind{"Photo shop", Shop | Service, 6}, false},
	{"shop", "books", Kind{"Book store", Shop, 30}, false},
	{"shop", "newsagent", Kind{"News stand", Shop, 4}, false},
	{"shop", "stationery", Kind{"Stationery store", Shop, 10}, false},
	{"shop", "copyshop", Kind{"Print shop", Shop | Service, 8}, false},
	{"shop", "art", Kind{"Art store", Shop | Culture, 8}, false},
	{"shop", "craft", Kind{"Craft store", Shop, 12}, false},
	{"shop", "music", Kind{"Music store", Shop, 12}, false},
	{"shop", "musical_instrument", Kind{"Musical instrument store", Shop, 12}, false},
	{"shop", "games", Kind{"Game store", Shop, 15}, false},
	{"shop", "video_games", Kind{"Video game store", Shop, 12}, false},
	{"shop", "toys", Kind{"Toy store", Shop, 20}, false},
	{"shop", "gift", Kind{"Gift shop", Shop, 10}, false},
	{"shop", "antiques", Kind{"Antique store", Shop, 10}, false},
	{"shop", "second_hand", Kind{"Thrift store", Shop, 15}, false},
	{"shop", "charity", Kind{"Thrift store", Shop, 15}, false},
	{"shop", "pawnbroker", Kind{"Pawn shop", Shop | Money, 8}, false},
	{"shop", "sports", Kind{"Sporting goods store", Shop, 25}, false},
	{"shop", "outdoor", Kind{"Outdoor sports store", Shop, 25}, false},
	{"shop", "bicycle", Kind{"Bicycle Shop", Shop, 20}, false},
	{"shop", "fishing", Kind{"Fishing store", Shop, 8}, false},
	{"shop", "pet", Kind{"Pet supply store", Shop, 15}, false},
	{"shop", "pet_grooming", Kind{"Pet groomer", Service, 8}, false},
	{"shop", "cannabis", Kind{"Cannabis store", Shop, 12}, false},
	{"shop", "e-cigarette", Kind{"Vaporizer store", Shop, 6}, false},
	{"shop", "tobacco", Kind{"Tobacco shop", Shop, 5}, false},
	{"shop", "lottery", Kind{"Lottery retailer", Shop, 1}, false},
	{"shop", "erotic", Kind{"Adult entertainment store", Shop, 8}, false},
	{"shop", "travel_agency", Kind{"Travel agency", Service | Office | Shop, 8}, false},
	{"shop", "money_lender", Kind{"Loan agency", Money, 4}, false},
	{"shop", "funeral_directors", Kind{"Funeral home", Service, 10}, false},
	{"shop", "storage_rental", Kind{"Self-storage facility", Service, 15}, false},
	{"shop", "locksmith", Kind{"Locksmith", Service, 6}, false},
	{"shop", "rental", Kind{"Equipment rental agency", Service | Shop, 8}, false},
	{"shop", "party", Kind{"Party store", Shop, 12}, false},
	{"shop", "wholesale", Kind{"Wholesaler", Shop, 40}, false},
	{"shop", "car", Kind{"Car dealer", Auto, 25}, false},
	{"shop", "car_repair", Kind{"Auto repair shop", Auto, 12}, false},
	{"shop", "car_parts", Kind{"Auto parts store", Auto | Shop, 15}, false},
	{"shop", "tyres", Kind{"Tire shop", Auto, 12}, false},
	{"shop", "motorcycle", Kind{"Motorcycle dealer", Auto, 15}, false},
	{"shop", "vacant", Kind{}, false},
	{"shop", "no", Kind{}, false},
	{"shop", "yes", Kind{"Store", Shop, 4}, false},
	{"shop", "*", Kind{"", Shop, 4}, false}, // named after the value

	{"leisure", "park", Kind{"Park", Nature, 0}, false},
	{"leisure", "nature_reserve", Kind{"Nature preserve", Nature, 0}, false},
	{"boundary", "national_park", Kind{"National park", Nature, 0}, false},
	{"boundary", "protected_area", Kind{"Nature preserve", Nature, 0}, false},
	{"leisure", "garden", Kind{"Garden", Nature, 5}, false},
	{"leisure", "dog_park", Kind{"Dog park", Nature, 15}, true},
	{"leisure", "playground", Kind{"Playground", Nature, 3}, true},
	{"leisure", "golf_course", Kind{"Golf course", Sport, 0}, false},
	{"leisure", "beach_resort", Kind{"Beach", Nature | Water, 60}, false},
	{"leisure", "marina", Kind{"Marina", Water | Transport | Sport, 60}, false},
	{"leisure", "sports_centre", Kind{"Sports complex", Sport | Culture, 80}, false},
	{"leisure", "sports_hall", Kind{"Sports complex", Sport | Culture, 30}, false},
	{"leisure", "fitness_centre", Kind{"Gym", Sport | Health, 20}, false},
	{"leisure", "stadium", Kind{"Stadium", Sport | Culture, 1500}, false},
	{"leisure", "ice_rink", Kind{"Ice skating rink", Sport, 60}, false},
	{"leisure", "swimming_pool", Kind{"Swimming pool", Sport, 20}, false},
	{"leisure", "water_park", Kind{"Water park", Sport | Culture, 100}, false},
	{"leisure", "bowling_alley", Kind{"Bowling alley", Sport | Culture, 80}, false},
	{"leisure", "escape_game", Kind{"Escape room center", Culture, 40}, false},
	{"leisure", "amusement_arcade", Kind{"Video arcade", Culture, 40}, false},
	{"leisure", "miniature_golf", Kind{"Miniature golf course", Sport, 50}, false},
	{"leisure", "dance", Kind{"Dance school", Sport | School | Culture, 10}, false},
	{"leisure", "track", Kind{"Athletic track", Sport, 5}, false},
	{"leisure", "pitch", Kind{"Athletic field", Sport, 5}, false},
	{"leisure", "horse_riding", Kind{"Equestrian facility", Sport, 20}, false},
	{"leisure", "picnic_table", Kind{}, false},

	{"natural", "beach", Kind{"Beach", Nature | Water, 200}, false},
	{"natural", "water", Kind{"Lake", Water, 0}, false},
	{"natural", "bay", Kind{"Bay", Water, 20}, false},
	{"natural", "wetland", Kind{"Wetland", Water | Nature, 0}, false},
	{"natural", "wood", Kind{"Woods", Nature, 0}, false},
	{"natural", "peak", Kind{"Mountain peak", Nature, 60}, false},
	{"natural", "cliff", Kind{"Cliff", Nature, 20}, false},
	{"natural", "cape", Kind{"Cape", Nature, 20}, false},
	{"natural", "spring", Kind{"Spring", Water | Nature, 5}, false},
	{"natural", "cave_entrance", Kind{"Cave", Nature, 40}, false},
	{"waterway", "waterfall", Kind{"Waterfall", Water | Nature, 80}, false},
	{"waterway", "river", Kind{"River", Water, 0}, false},
	{"waterway", "stream", Kind{"Creek", Water, 0}, false},
	{"waterway", "canal", Kind{"Canal", Water, 0}, false},
	{"landuse", "reservoir", Kind{"Reservoir", Water, 0}, false},
	{"landuse", "cemetery", Kind{"Cemetery", Nature | Worship, 0}, false},
	{"landuse", "forest", Kind{"Woods", Nature, 0}, false},
	{"landuse", "recreation_ground", Kind{"Recreation ground", Nature | Sport, 0}, false},
	{"landuse", "winter_sports", Kind{"Ski resort", Sport, 100}, false},
	{"place", "island", Kind{"Island", Nature, 0}, false},
	{"place", "islet", Kind{"Island", Nature, 0}, false},
	{"place", "square", Kind{"Plaza", Culture | Nature, 60}, false},

	{"historic", "castle", Kind{"Castle", Culture, 300}, false},
	{"historic", "fort", Kind{"Historical landmark", Culture, 300}, false},
	{"historic", "monument", Kind{"Monument", Culture, 60}, false},
	{"historic", "memorial", Kind{"Memorial", Culture, 4}, false},
	{"historic", "archaeological_site", Kind{"Historical landmark", Culture, 20}, false},
	{"historic", "ruins", Kind{"Historical landmark", Culture, 20}, false},
	{"historic", "building", Kind{"Historical landmark", Culture, 10}, false},
	{"man_made", "lighthouse", Kind{"Lighthouse", Culture, 80}, false},
	{"man_made", "observatory", Kind{"Observatory", Culture, 60}, false},

	{"craft", "brewery", Kind{"Brewery", Food | Shop, 60}, false},
	{"craft", "winery", Kind{"Winery", Food | Shop, 60}, false},
	{"craft", "distillery", Kind{"Distillery", Food | Shop, 40}, false},
	{"craft", "caterer", Kind{"Caterer", Food, 8}, false},
	{"craft", "*", Kind{"", Service | Shop, 4}, false},

	{"office", "lawyer", Kind{"Law firm", Office | Service, 6}, false},
	{"office", "notary", Kind{"Notary public", Office | Service, 5}, false},
	{"office", "accountant", Kind{"Accountant", Office | Service | Money, 5}, false},
	{"office", "tax_advisor", Kind{"Tax preparation service", Office | Service | Money, 5}, false},
	{"office", "insurance", Kind{"Insurance agency", Office | Service | Money, 5}, false},
	{"office", "financial", Kind{"Financial institution", Office | Money, 5}, false},
	{"office", "financial_advisor", Kind{"Financial consultant", Office | Money, 5}, false},
	{"office", "estate_agent", Kind{"Real estate agency", Office | Service, 5}, false},
	{"office", "employment_agency", Kind{"Employment agency", Office | Service, 5}, false},
	{"office", "travel_agent", Kind{"Travel agency", Office | Service | Shop, 6}, false},
	{"office", "educational_institution", Kind{"Educational institution", Office | School, 8}, false},
	{"office", "ngo", Kind{"Non-profit organization", Office | Civic | Service, 6}, false},
	{"office", "charity", Kind{"Charity", Office | Civic | Service, 6}, false},
	{"office", "foundation", Kind{"Foundation", Office | Civic | Service, 5}, false},
	{"office", "association", Kind{"Association / Organization", Office | Civic | Service, 5}, false},
	{"office", "political_party", Kind{"Political party office", Office | Civic, 8}, false},
	{"office", "politician", Kind{"Political party office", Office | Civic, 8}, false},
	{"office", "religion", Kind{"Religious organization", Office | Worship, 5}, false},
	{"office", "coworking", Kind{"Coworking space", Office, 15}, false},
	{"office", "vacant", Kind{}, false},
	{"office", "no", Kind{}, false},
	{"office", "*", Kind{"Corporate office", Office | Service, 5}, false},

	{"tourism", "attraction", Kind{"Tourist attraction", Culture | Nature, 200}, false},
	{"club", "*", Kind{"Social club", Culture | Sport, 8}, false},
}

var ruleIndex, keys = func() (map[string]int, map[string]bool) {
	index, keys := map[string]int{}, map[string]bool{}
	for i, r := range rules {
		index[r.key+"="+r.value] = i
		keys[r.key] = true
	}
	for _, k := range laneKeys {
		keys[k] = true
	}
	return index, keys
}()

var ruleKeys = func() (out []string) {
	seen := map[string]bool{}
	for _, r := range rules {
		if !seen[r.key] {
			seen[r.key] = true
			out = append(out, r.key)
		}
	}
	return out
}()

// findRule returns the first rule for tags, or nil when they are not a place.
func findRule(tags map[string]string) *rule {
	best := -1
	for _, k := range ruleKeys {
		for _, v := range strings.Split(tags[k], ";") {
			if v = strings.TrimSpace(v); v == "" {
				continue
			}
			i, ok := ruleIndex[k+"="+v]
			if !ok {
				i, ok = ruleIndex[k+"=*"]
			}
			if ok && rules[i].Group != 0 && (best < 0 || i < best) {
				best = i
			}
		}
	}
	if best < 0 {
		return nil
	}
	return &rules[best]
}

var cuisines = map[string]string{ // where adding " restaurant" to the tag is wrong or not what others call it
	"burger": "Hamburger restaurant", "sandwich": "Sandwich shop", "coffee_shop": "Coffee shop", "coffee": "Coffee shop",
	"bubble_tea": "Bubble tea store", "ice_cream": "Ice cream shop", "donut": "Donut shop", "steak_house": "Steak house",
	"barbecue": "Barbecue restaurant", "bbq": "Barbecue restaurant", "wings": "Chicken wings restaurant", "tea": "Tea house",
	"dessert": "Dessert shop", "breakfast": "Breakfast restaurant", "diner": "Diner", "bagel": "Bagel shop", "juice": "Juice shop",
	"fish_and_chips": "Fish & chips restaurant", "noodle": "Noodle shop", "noodles": "Noodle shop", "asian": "Asian restaurant", "poke": "Poke bar",
	"hot_dog": "Hot dog restaurant", "cake": "Cake shop", "bakery": "Bakery", "tex-mex": "Tex-Mex restaurant", "bar&grill": "Bar & grill",
}

// Restaurants that can carry their cuisine in the category; others only list it.
var cuisineWords = map[string]bool{}

func init() {
	for _, c := range strings.Fields(`pizza chinese japanese italian indian korean thai vietnamese mexican greek
		sushi chicken seafood american french mediterranean middle_eastern lebanese turkish persian pakistani caribbean
		jamaican ethiopian portuguese spanish german filipino taiwanese ramen kebab shawarma falafel vegetarian vegan
		afghan african brazilian british canadian cuban egyptian hungarian indonesian iranian irish israeli latin_american
		malaysian mongolian moroccan nepalese peruvian polish russian salvadoran sri_lankan syrian tibetan ukrainian
		argentinian colombian venezuelan hawaiian halal burrito taco pasta dumpling cantonese fusion soup`) {
		cuisineWords[c] = true
	}
}

var faiths = map[string]string{
	"christian": "Church", "muslim": "Mosque", "jewish": "Synagogue", "hindu": "Hindu temple",
	"buddhist": "Buddhist temple", "sikh": "Gurudwara", "taoist": "Taoist temple", "jain": "Jain temple",
}

var waters = map[string]string{
	"pond": "Pond", "river": "River", "reservoir": "Reservoir", "canal": "Canal", "lagoon": "Lagoon", "harbour": "Harbor",
}

func sentence(tag string) string {
	s := strings.ReplaceAll(strings.TrimSpace(tag), "_", " ")
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func firstValue(v string) string {
	v, _, _ = strings.Cut(v, ";")
	return strings.ToLower(strings.TrimSpace(v))
}

// classify names the kind of place and says how prominent it is. size is in m²
// for areas and in m for rivers.
func classify(r *rule, tags map[string]string, size float64) Kind {
	k := r.Kind
	switch r.key + "=" + r.value {
	case "amenity=restaurant", "amenity=fast_food", "amenity=cafe":
		c := firstValue(tags["cuisine"])
		if name, ok := cuisines[c]; ok {
			k.Category = name
		} else if cuisineWords[c] {
			k.Category = sentence(c) + " restaurant"
		}
	case "amenity=place_of_worship":
		if name, ok := faiths[firstValue(tags["religion"])]; ok {
			k.Category = name
		}
	case "natural=water":
		if name, ok := waters[firstValue(tags["water"])]; ok {
			k.Category = name
		}
	case "railway=station":
		switch firstValue(tags["station"]) {
		case "subway":
			k.Category = "Subway station"
		case "light_rail":
			k.Category = "Light rail station"
		}
	case "amenity=bicycle_rental":
		if tags["bicycle_rental"] == "docking_station" || tags["network"] != "" {
			k.Category = "Bike sharing station" // often named after what is next to it
		}
	case "amenity=parking":
		if p := tags["parking"]; p == "multi-storey" || p == "underground" {
			k.Category = "Parking garage"
		}
	case "leisure=sports_centre", "leisure=pitch":
		switch firstValue(tags["sport"]) {
		case "ice_hockey", "ice_skating":
			k.Category = "Ice skating rink"
		case "swimming":
			k.Category = "Swimming pool"
		case "tennis":
			k.Category = "Tennis court"
		case "soccer":
			k.Category = "Soccer field"
		case "baseball", "softball":
			k.Category = "Baseball field"
		case "basketball":
			k.Category = "Basketball court"
		case "cricket":
			k.Category = "Cricket ground"
		case "fitness":
			k.Category = "Gym"
		}
	}
	if k.Category == "" { // shop=* and craft=*
		k.Category = sentence(firstValue(tags[r.key]))
		if r.key == "shop" {
			k.Category += " store"
		}
	}
	// The scale: a park of 1 ha is as known as a place with 100 reviews, one of
	// 160 ha as one with about 6000.
	ha := size / 10000
	switch r.key + "=" + r.value {
	case "leisure=park", "leisure=nature_reserve", "boundary=national_park", "natural=water", "landuse=reservoir", "place=island":
		k.Weight = int(100 * math.Pow(ha, 0.8))
	case "boundary=protected_area", "leisure=golf_course", "landuse=cemetery", "natural=wood", "landuse=forest", "landuse=recreation_ground", "natural=wetland", "place=islet":
		k.Weight = int(30 * math.Pow(ha, 0.8))
	case "waterway=river", "waterway=canal":
		k.Weight = int(size / 10)
	case "waterway=stream":
		k.Weight = int(size / 50)
	case "amenity=university", "amenity=college", "amenity=hospital", "shop=mall", "natural=beach", "aeroway=aerodrome":
		k.Weight += int(60 * math.Pow(ha, 0.8))
	}
	if tags["wikidata"] != "" || tags["wikipedia"] != "" {
		k.Weight = k.Weight*2 + 20
	}
	return k
}

// groupOf turns one of the scraped category names into groups; 0 is unknown.
func groupOf(category string) Group {
	c := " " + strings.ToLower(category) + " "
	var g Group
	for _, w := range categoryWords {
		if strings.Contains(c, w.word) {
			g |= w.group
		}
	}
	return g
}

// Words are matched with a space before them, so " bar" does not fit "embargo".
var categoryWords = func() (out []struct {
	word  string
	group Group
}) {
	for g, words := range map[Group]string{
		Food: `restaurant,cafe,café,coffee,bakery,bar ,bar &,pub ,gastropub,pizza,takeaway,takeout,food,caterer,catering,dessert,ice cream,tea ,tea house,
			deli ,diner,bistro,grill,steak,sushi,pastry,donut,sandwich,juice,brewery,brewpub,winery,beer,wine bar,cake,candy,chocolate,confectionery,butcher,noodle,creperie,
			bagel,lounge,night club,cocktail,meal,buffet,market,fruit,seafood,cheese,patisserie,bubble tea,frozen yogurt,cookie,distillery,snack bar,poke,delicatessen,spice,meat,live music`,
		Shop: `store,shop ,supermarket,market,boutique,florist,supplier,dealer,wholesaler,retailer,grocer,jeweler,optician,outlet,nursery,garden center,
			gallery,manufacturer,distributor,tailor,travel agency,wholesale,showroom,mattress,photo`,
		Mall:    `shopping mall,shopping center,shopping centre,plaza,market ,farmers`,
		Health:  `hospital,clinic,doctor,dent,pharmacy,drug store,medical,physio,physical therap,optom,optician,eye care,veterinar,health,therap,chiro,massage,nursing,surgeon,orthodont,psycholog,laboratory,dermatolog,physician,midwife,hospice,spa ,pediatric,naturopath,acupunct,rehabilitation,x-ray,hearing,diagnostic,wellness,skin care,facial,beauty`,
		Money:   `bank ,financ,currency,money,credit union,insurance,investment,accountant,tax ,loan,mortgage,pawn,check cashing,trust bank,bookkeep`,
		Lodging: `hotel,motel,hostel,inn ,lodg,guest house,bed & breakfast,resort,campground,serviced,vacation`,
		School: `school,college,university,preschool,kindergarten,day care,child care,daycare,education,tutor,learning,academ,training,montessori,institut,dance,
			faculty,student,campus`,
		Worship: `church,mosque,temple,synagogue,gurudwara,worship,religious,cathedral,chapel,monastery,parish,shrine,ministry,congregation,cemetery,buddhist,hindu`,
		Nature: `park ,garden,playground,trail,hiking,beach,nature,woods,forest,wildlife,conservation,ravine,cemetery,picnic,field ,recreation,island,scenic,zoo ,
			botanical,plaza,tourist attraction,observation,ecological,campground,outdoor`,
		Water:     `lake,river,pond,creek,stream,beach,harbor,harbour,marina,waterfall,bay ,reservoir,canal,wetland,yacht,boat`,
		Sport:     `gym ,fitness,sport,stadium,arena,rink,swimming,pool ,tennis,golf,yoga,pilates,athletic,soccer,hockey,bowling,martial,climbing,recreation,club,curling,community center,basketball,baseball,ski ,skating,personal trainer,badminton,squash,dance,boxing,cricket,water park,marina,leisure`,
		Culture:   `museum,gallery,theat,cinema,library,attraction,venue,cultur,art ,arts ,historic,landmark,monument,memorial,sculpture,community center,club,amusement,aquarium,zoo ,casino,hall ,auditorium,performing,arcade,escape,night club,event,plaza,heritage,exhibi,convention,studio,entertainment,concert,castle,observatory,fountain,planetarium`,
		Civic:     `government,city hall,courthouse,court ,police,fire station,embassy,consulate,post office,federal,municipal,city department,public,ministry,social service,community center,non-profit,charity,license,passport,association,organization,political,military,immigration,legislat,provincial,state office,city government`,
		Transport: `station ,airport,bus ,train,subway,transit,ferry,terminal,transport,bicycle rental,bike sharing,marina,light rail,railway,boat`,
		Auto:      `gas station,car ,auto,tire,truck,vehicle,motorcycle,oil change,charging,mechanic,collision,towing,transmission,muffler,brake,used car,wheel`,
		Service: `service,salon,barber,laundr,dry clean,cleaner,repair,agency,agent,tailor,locksmith,rental,funeral,storage,print,photograph,spa ,tattoo,groom,contractor,hair,nail,massage,travel,veterinar,
			shipping,courier,mailing,post office,consultant,lawyer,law firm,attorney,notary,beauty,animal,kennel,recycling,toilet,restroom,plumber,electrician,plaster,event,studio,cosmetic,wax,brow,lash,alteration,photo`,
		Office:    `office,company,corporate,firm ,lawyer,attorney,notary,agency,consultant,accountant,organization,association,coworking,headquarters,software,insurance,financ,non-profit,charity,business center,employment,real estate,investment,architect,design,market research,marketing,advertising,engineer,studio`,
		Parking:   `parking`,
		Cash:      `atm `,
		Residence: `apartment,condominium,housing,retirement,nursing home,assisted living,senior`,
	} {
		for _, w := range strings.Split(words, ",") {
			out = append(out, struct {
				word  string
				group Group
			}{" " + strings.TrimLeft(w, " \n\t"), g})
		}
	}
	return out
}()
