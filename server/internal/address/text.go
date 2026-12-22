// Package address finds street addresses, streets, crossings and postcodes by text,
// and the address at a point. It works on a file of its own, built from open address
// lists and OpenStreetMap (build.go), and never records what somebody looks up.
package address

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// ---------------------------------------------------------------- words

// Each line: the word used for comparing, how it is written, other spellings.
const typeList = `st St street str rue
avenue Ave ave av aven
road Rd rd chemin ch
boulevard Blvd blvd boul bd bvd
drive Dr dr drv
crescent Cres cres cr croissant crois
court Crt crt ct cour
place Pl pl
square Sq sq carre
lane Lane ln laneway lanewy
way Way wy
trail Trail trl tr
terrace Terr terr ter tce
circle Cir cir crcl circ cercle
gardens Gdns gdns gdn garden
parkway Pkwy pkwy pky pkway
highway Hwy hwy hiway autoroute
freeway Fwy fwy
expressway Expy expy expwy
sideroad Sideroad siderd sdrd sideline
line Line ligne
concession Concession conc conces
townline Townline tline
route Route rte
montee Montée
rang Rang
promenade Promenade prom prmnde
allee Allée
impasse Impasse
esplanade Esplanade espl
private Private pvt priv
gate Gate gt
mews Mews
path Path
pathway Pathway ptwy ptway pathwy
heights Hts hts
hill Hill
hills Hills
grove Grove grv
quay Quay quai
close Close cs
common Common commons
circuit Circuit crct circt
crossing Crossing crssng xing
point Point pt pte pointe
island Island ile isl
row Row
run Run
walk Walk
view View
green Green grn
wood Wood
woods Woods wds
park Park pk parc
ridge Ridge
landing Landing landng
harbour Harbour harbor harbr
lawn Lawn lwn
mall Mall
wharf Wharf
bend Bend
bay Bay
cove Cove
glen Glen
hollow Hollow
loop Loop
manor Manor
pass Pass
vista Vista
village Village villge
chase Chase
driveway Driveway drvway
greenway Greenway grnway
rise Rise
alley Alley aly
turnpike Tpke tpke
pike Pike
plaza Plaza plz
bridge Bridge
causeway Causeway
cut Cut
end End
meadow Meadow
meadows Meadows
mount Mount mt mont
orchard Orchard
beach Beach
roadway Roadway rdwy
viaduct Viaduct
vale Vale
link Link
wynd Wynd
parade Parade`

const directionList = `n N north nord
s S south sud
e E east est
w W west ouest
ne NE northeast nordest
nw NW northwest nordouest
se SE southeast sudest
sw SW southwest sudouest`

var (
	canon     = map[string]string{} // spelling -> word for comparing
	typeShown = map[string]string{}
	dirShown  = map[string]string{}
	spellings []string // of types and directions, for words still being typed
)

func init() {
	for shown, list := range map[*map[string]string]string{&typeShown: typeList, &dirShown: directionList} {
		for _, l := range strings.Split(list, "\n") {
			f := strings.Fields(l)
			(*shown)[f[0]] = f[1]
			for i, w := range f {
				if i != 1 {
					canon[w] = f[0]
					spellings = append(spellings, w)
				}
			}
		}
	}
	for w, c := range map[string]string{"saint": "st", "sainte": "st", "ste": "st", "fort": "ft", "doctor": "drive", "centre": "center", "ctr": "center", "theatre": "theater",
		"cty": "county", "reg": "regional"} {
		canon[w] = c
	}
	for i, w := range strings.Fields(`zero one two three four five six seven eight nine ten eleven twelve thirteen fourteen fifteen sixteen seventeen eighteen nineteen`) {
		canon[w] = strconv.Itoa(i)
	}
	for i, w := range strings.Fields(`zeroth first second third fourth fifth sixth seventh eighth ninth tenth eleventh twelfth thirteenth fourteenth fifteenth sixteenth seventeenth eighteenth nineteenth`) {
		canon[w] = strconv.Itoa(i)
	}
	for i, w := range strings.Fields(`twenty thirty forty fifty sixty seventy eighty ninety`) {
		canon[w] = strconv.Itoa(20 + 10*i)
		canon[strings.TrimSuffix(w, "y")+"ieth"] = strconv.Itoa(20 + 10*i)
	}
}

var ordinal = regexp.MustCompile(`^(\d+)(st|nd|rd|th|e|eme|er|re)$`)

// words cuts text into lower-case words without accents and punctuation. A letter
// joined by & or ' stays: A&W, O'Connor.
func words(s string) []string {
	var b strings.Builder
	for _, r := range norm.NFKD.String(strings.ToLower(s)) {
		switch {
		case unicode.Is(unicode.Mn, r), r == '\'', r == '’', r == '‘', r == '`', r == '.':
		case unicode.IsLetter(r), unicode.IsDigit(r):
			b.WriteRune(r)
		default:
			b.WriteByte(' ')
		}
	}
	ws := strings.Fields(b.String())
	if len(ws) > 1 { // "the" is said or not
		ws = slices.DeleteFunc(ws, func(w string) bool { return w == "the" })
	}
	return ws
}

// alike gives each word its one spelling for comparing. "Thirty Ninth" becomes 39.
func alike(ws []string) []string {
	out := make([]string, 0, len(ws))
	tens := false
	for _, w := range ws {
		c, known := canon[w]
		if !known {
			c = w
			if m := ordinal.FindStringSubmatch(w); m != nil {
				c = m[1]
			}
		}
		if tens && len(c) == 1 && c[0] >= '1' && c[0] <= '9' && !isNumber(w) {
			last := out[len(out)-1]
			out[len(out)-1] = last[:1] + c
			tens = false
			continue
		}
		tens = known && len(c) == 2 && c[0] >= '2' && c[1] == '0' && !isNumber(w) && !strings.HasSuffix(w, "ieth")
		out = append(out, c)
	}
	return out
}

func isNumber(s string) bool {
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}

// Name is a street name taken apart.
type Name struct {
	Core []string // what tells it from other streets
	Type string
	Dir  string
}

var frenchFirst = map[string]bool{"rue": true, "avenue": true, "av": true, "chemin": true, "ch": true, "boulevard": true, "boul": true, "place": true, "route": true, "montee": true, "rang": true, "cote": true,
	"allee": true, "promenade": true, "croissant": true, "impasse": true, "autoroute": true, "ruelle": true, "carre": true, "cour": true}

// numbered are types that come before or after a number: Highway 7, 7 Hwy, County Road 11, County 11 Rd.
var numbered = map[string]bool{"highway": true, "road": true, "line": true, "concession": true, "sideroad": true, "route": true, "freeway": true, "townline": true, "st": true, "avenue": true}

// ParseName takes a street name apart, the same way whatever the spelling.
func ParseName(s string) Name {
	raw := words(s)
	ws := alike(raw)
	var n Name
	if len(ws) > 1 && dirShown[ws[len(ws)-1]] != "" {
		n.Dir, ws = ws[len(ws)-1], ws[:len(ws)-1]
	} else if len(ws) > 2 && dirShown[ws[0]] != "" && typeShown[ws[len(ws)-1]] != "" {
		n.Dir, ws, raw = ws[0], ws[1:], raw[1:]
	}
	switch last := len(ws) - 1; {
	case last > 0 && typeShown[ws[last]] != "":
		n.Type, ws = ws[last], ws[:last]
	case last > 0 && frenchFirst[raw[0]] && typeShown[ws[0]] != "":
		n.Type, ws = ws[0], ws[1:]
		for len(ws) > 1 && (ws[0] == "de" || ws[0] == "du" || ws[0] == "des" || ws[0] == "la") {
			ws = ws[1:]
		}
	}
	if n.Type == "" && len(ws) > 1 {
		for i, w := range ws[:len(ws)-1] {
			if numbered[w] && isNumber(ws[i+1]) {
				n.Type = w
				ws = append(append([]string{}, ws[:i]...), ws[i+1:]...)
				break
			}
		}
	}
	n.Core = ws
	return n
}

// Key is equal for two spellings of one street name.
func (n Name) Key() string { return strings.Join(n.Core, " ") + "|" + n.Type + "|" + n.Dir }

// ---------------------------------------------------------------- house numbers

// Number is a house number with what follows it: 12, 12A, 12 1/2.
type Number struct {
	N      uint32
	Suffix string // "", "A", "1/2"
}

func (n Number) String() string {
	if n.Suffix != "" && n.Suffix[0] >= '0' && n.Suffix[0] <= '9' {
		return strconv.Itoa(int(n.N)) + " " + n.Suffix
	}
	return strconv.Itoa(int(n.N)) + n.Suffix
}

const maxNumber = 9_999_999

var numberText = regexp.MustCompile(`^(\d{1,7})(?:\.0)?\s*(?:([A-Za-z]{1,2})|(1/2|½))?$`)

// ParseNumber reads a house number.
func ParseNumber(s string) (Number, bool) {
	m := numberText.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil {
		return Number{}, false
	}
	n, _ := strconv.Atoi(m[1])
	if s := strings.ToLower(m[2]); s == "st" || s == "nd" || s == "rd" || s == "th" { // 16th is no house number
		return Number{}, false
	}
	if n == 0 || n > maxNumber {
		return Number{}, false
	}
	out := Number{uint32(n), strings.ToUpper(m[2])}
	if m[3] != "" {
		out.Suffix = "1/2"
	}
	return out, true
}

var separators = regexp.MustCompile(`\s*[;,]\s*|\s*[-–]\s*`)

// parseNumbers also reads lists and ranges as address lists write them: 12-16, 12;14.
func parseNumbers(s string) (out []Number) {
	for i, p := range separators.Split(strings.TrimSpace(s), 6) {
		if n, ok := ParseNumber(p); ok && i < 5 {
			out = append(out, n)
		}
	}
	return out
}

// ---------------------------------------------------------------- how things are written

// short writes a street name with the usual abbreviations: "Example Street West" as "Example St W".
func short(s string) string {
	fs := strings.Fields(capitalOrdinal.ReplaceAllStringFunc(tidyCase(s), strings.ToLower))
	end := len(fs)
	if end > 1 {
		if d := dirShown[canon[strings.ToLower(strings.Trim(fs[end-1], "."))]]; d != "" {
			fs[end-1] = d
			end--
		}
	}
	if end > 1 {
		w := strings.ToLower(strings.Trim(fs[end-1], "."))
		if c := canon[w]; typeShown[c] != "" && !(c == "st" && strings.HasPrefix(w, "sa")) {
			fs[end-1] = typeShown[c]
		}
	}
	// Lists that keep the type apart have "7 Hwy" and "County 11 Rd".
	if end > 1 && isNumber(fs[end-2]) {
		switch fs[end-1] {
		case "Hwy", "Rd", "Route", "Line":
			if fs[end-1] == "Hwy" || end > 2 {
				fs[end-2], fs[end-1] = fs[end-1], fs[end-2]
			}
		}
	}
	return strings.Join(fs, " ")
}

var capitalOrdinal = regexp.MustCompile(`\b\d+(?:ST|ND|RD|TH)\b`)

// tidyCase writes names that come in capitals as names: "ST. CLAIR" as "St. Clair".
func tidyCase(s string) string {
	s = strings.TrimSpace(s)
	if s != strings.ToUpper(s) || len(s) < 3 {
		return s
	}
	rs := []rune(strings.ToLower(s))
	start := true
	for i, r := range rs {
		if start && unicode.IsLetter(r) {
			rs[i] = unicode.ToUpper(r)
		}
		// The s of MOORE'S stays small, the C of O'CONNOR doesn't.
		start = !unicode.IsLetter(r) && !unicode.IsDigit(r) && !(r == '\'' && (i+2 >= len(rs) || !unicode.IsLetter(rs[i+2])))
	}
	out := smallWords.ReplaceAllStringFunc(string(rs), strings.ToLower)
	if strings.HasPrefix(out, "Mc") && len(rs) > 3 {
		rs[2] = unicode.ToUpper(rs[2])
		out = string(rs)
	}
	return out
}

var smallWords = regexp.MustCompile(`[ -](?:Of|The|And|On|De|Du|Des|La|Le)[ -]`)

func tidyCity(s string) string {
	s, _, _ = strings.Cut(s, " / ") // two official languages
	if len(s) > 7 && strings.EqualFold(s[:7], "former ") {
		s = s[7:]
	}
	return tidyCase(s)
}

func tidyPostcode(s string) string {
	return strings.ToUpper(strings.Join(strings.FieldsFunc(s, func(r rune) bool { return r == ' ' || r == '-' }), ""))
}

var spacedCode = regexp.MustCompile(`^([A-Z]\d[A-Z])(\d[A-Z]\d)$|^([A-Z]{1,2}\d[A-Z\d]?)(\d[A-Z]{2})$`)

// showPostcode puts the space where countries that use one have it.
func showPostcode(s string) string {
	return strings.TrimSpace(spacedCode.ReplaceAllString(s, "$1$3 $2$4"))
}
