package bot

import "strings"

// vacancyRegionAliases maps cities, states and regions to one of the supported
// countries, so a vacancy location such as "Greater Sydney Area" resolves to a
// country. Only names that clearly belong to one supported country are listed.
// Names shared by places in more than one supported country are left out on
// purpose (Perth: Australia and Scotland; Wellington: New Zealand and New South
// Wales; Vancouver: Canada and Washington state; Dublin: Ireland and
// California; Victoria: an Australian state and a Canadian city; Georgia: a
// US state and a country; "CA" and "WA" abbreviations). A location naming
// places in two countries ("London, Ontario") names both and stays unresolved.
var vacancyRegionAliases = map[string][]string{
	"australia": {"sydney", "melbourne", "brisbane", "adelaide", "canberra", "hobart", "gold coast",
		"newsouthwales", "nsw", "queensland", "qld", "tasmania", "south australia", "western australia", "northern territory", "australian capital territory"},
	"united kingdom": {"london", "manchester", "edinburgh", "glasgow", "leeds", "liverpool", "bristol", "belfast", "cardiff", "northernireland"},
	"canada":         {"toronto", "montreal", "ottawa", "calgary", "edmonton", "winnipeg", "ontario", "quebec", "britishcolumbia", "alberta", "manitoba", "saskatchewan", "nova scotia", "new brunswick", "newfoundland", "prince edward island"},
	"new zealand":    {"auckland", "christchurch"},
	"ireland":        {"cork", "galway", "limerick"},
	"germany":        {"berlin", "munich", "münchen", "frankfurt", "hamburg", "cologne", "köln", "stuttgart", "düsseldorf", "dusseldorf"},
	"france":         {"paris", "lyon", "marseille", "toulouse"},
	"united states": {"new york", "los angeles", "san francisco", "chicago", "boston", "seattle", "houston", "dallas", "denver", "atlanta",
		"miami", "philadelphia", "phoenix", "san diego", "san jose", "washington dc", "district of columbia",
		"alabama", "alaska", "arizona", "arkansas", "california", "colorado", "connecticut", "delaware", "florida", "hawaii", "idaho",
		"illinois", "indiana", "iowa", "kansas", "kentucky", "louisiana", "maine", "maryland", "massachusetts", "michigan", "minnesota",
		"mississippi", "missouri", "montana", "nebraska", "nevada", "new hampshire", "new jersey", "new mexico", "north carolina",
		"north dakota", "ohio", "oklahoma", "oregon", "pennsylvania", "rhode island", "south carolina", "south dakota", "tennessee",
		"texas", "utah", "vermont", "virginia", "wisconsin", "wyoming", "newengland"},
}

// vacancyCountryAliases is applicationCountryAliases extended with regions,
// used to resolve the country a sponsorship question is about.
var vacancyCountryAliases = func() map[string][]string {
	out := map[string][]string{}
	for name, aliases := range applicationCountryAliases {
		out[name] = append(append([]string(nil), aliases...), vacancyRegionAliases[name]...)
	}
	return out
}()

// Region names that contain another place's name are joined into one neutral
// token first, so "New South Wales" never names Wales, "New England" never
// names England, "British Columbia" never reads as British and "Northern
// Ireland" never names Ireland. The joined tokens are not country aliases.
var regionJoiner = strings.NewReplacer(
	" new south wales ", " newsouthwales ",
	" new england ", " newengland ",
	" british columbia ", " britishcolumbia ",
	" northern ireland ", " northernireland ",
)
