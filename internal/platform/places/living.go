package places

import (
	"regexp"
	"slices"
	"strings"
	"sync"

	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
)

// postcodes are the forms of postal codes with the countries that use them, as far as they tell countries apart.
var postcodes = []struct {
	rx        *regexp.Regexp
	countries string
}{
	{regexp.MustCompile(`^\d{5}$`), "DE FR IT ES FI GR HR EE LT US TR UA RS BA ME MX MY TH ID KR IL SA MA EG PK VN PE"},
	{regexp.MustCompile(`^\d{4}$`), "AT CH LI BE DK NO LU HU BG SI CY AL MK MD GE AM AU NZ ZA PH AR"},
	{regexp.MustCompile(`^\d{4} ?[A-Z]{2}$`), "NL"},
	{regexp.MustCompile(`^\d{2}-\d{3}$`), "PL"},
	{regexp.MustCompile(`^\d{4}-\d{3}$`), "PT"},
	{regexp.MustCompile(`^\d{3} \d{2}$`), "SE CZ SK GR"},
	{regexp.MustCompile(`^\d{6}$`), "RO IN RU SG CN BY KZ NG CO"},
	{regexp.MustCompile(`^[A-Z]{1,2}\d[A-Z\d]? ?\d[A-Z]{2}$`), "GB"},
	{regexp.MustCompile(`^[A-Z]\d[A-Z] ?\d[A-Z]\d$`), "CA"},
}

// dialCodes are the countries behind the first digits of an international number.
var dialCodes = map[string]string{
	"49": "DE", "43": "AT", "41": "CH", "423": "LI", "33": "FR", "31": "NL", "32": "BE", "352": "LU", "34": "ES", "351": "PT", "39": "IT", "353": "IE",
	"45": "DK", "46": "SE", "47": "NO", "358": "FI", "354": "IS", "48": "PL", "420": "CZ", "421": "SK", "36": "HU", "40": "RO", "359": "BG", "30": "GR",
	"385": "HR", "386": "SI", "372": "EE", "371": "LV", "370": "LT", "356": "MT", "357": "CY", "44": "GB", "381": "RS", "387": "BA", "382": "ME", "355": "AL",
	"389": "MK", "380": "UA", "373": "MD", "375": "BY", "90": "TR", "995": "GE", "374": "AM", "972": "IL", "971": "AE", "966": "SA", "20": "EG", "212": "MA",
	"27": "ZA", "234": "NG", "254": "KE", "251": "ET", "91": "IN", "92": "PK", "86": "CN", "852": "HK", "886": "TW", "81": "JP", "82": "KR", "65": "SG",
	"60": "MY", "62": "ID", "63": "PH", "84": "VN", "66": "TH", "61": "AU", "64": "NZ", "55": "BR", "52": "MX", "54": "AR", "56": "CL", "57": "CO", "51": "PE",
	"506": "CR", "1": "US CA", "7": "RU KZ",
}

// Living tells the country of an address by its town, postal code and phone number, "" when they do not agree on one. sure
// is false when only the phone number tells: people move and keep theirs.
func Living(city, postcode, phone string) (code string, sure bool) {
	towns, main := townCountries(city)
	form := postcodeCountries(postcode)
	dial := dialCountries(phone)
	found := towns
	switch {
	case len(towns) == 0:
		found = form
	case len(form) > 0:
		if found = both(towns, form); len(found) == 0 {
			return "", false // the town is not where such a code is
		}
	}
	switch {
	case len(found) == 1:
		return found[0], true
	case len(found) == 0:
		if len(dial) == 1 {
			return dial[0], false
		}
		return "", false
	}
	if d := both(found, dial); len(d) == 1 {
		return d[0], true
	}
	if slices.Contains(found, main) {
		return main, true
	}
	return "", false
}

func both(a, b []string) []string {
	return slices.DeleteFunc(slices.Clone(a), func(c string) bool { return !slices.Contains(b, c) })
}

// muchLarger is how many times larger a town is than its namesakes when its name alone means it.
const muchLarger = 5

// townCountries are the countries with a town of that name; main is the one people mean without saying so.
func townCountries(city string) (codes []string, main string) {
	add := func(c string) {
		if !slices.Contains(codes, c) {
			codes = append(codes, c)
		}
	}
	if a, ok := gazetteer[key(city)]; ok && a.City {
		main = a.Countries[0]
		add(main)
	}
	list := Lookup(city)
	for _, p := range list {
		add(p.Country)
	}
	if main == "" && len(list) > 0 {
		i := slices.IndexFunc(list, func(p Place) bool { return p.Country != list[0].Country })
		if i < 0 || list[0].Population >= muchLarger*max(list[i].Population, 1) {
			main = list[0].Country
		}
	}
	return codes, main
}

func postcodeCountries(postcode string) []string {
	postcode = strings.ToUpper(strings.TrimSpace(postcode))
	if letter, rest, ok := strings.Cut(postcode, "-"); ok { // D-20095
		if c := plateCodes[letter]; c != "" && rest != "" {
			return []string{c}
		}
	}
	for _, p := range postcodes {
		if p.rx.MatchString(postcode) {
			return strings.Fields(p.countries)
		}
	}
	return nil
}

// plateCodes are the letters people write in front of a postal code.
var plateCodes = map[string]string{"D": "DE", "DE": "DE", "A": "AT", "AT": "AT", "CH": "CH", "FL": "LI", "L": "LU", "LU": "LU", "B": "BE", "BE": "BE",
	"F": "FR", "FR": "FR", "I": "IT", "IT": "IT", "E": "ES", "ES": "ES", "NL": "NL", "DK": "DK", "S": "SE", "SE": "SE", "SI": "SI", "H": "HU", "HU": "HU"}

// dialCountries reads "+49 40 123" and "0049 40 123"; a number without its country says nothing.
func dialCountries(phone string) []string {
	phone = strings.TrimSpace(phone)
	n := strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, phone)
	switch {
	case strings.HasPrefix(strings.TrimLeft(phone, "( "), "+"):
	case strings.HasPrefix(n, "00"):
		n = n[2:]
	default:
		return nil
	}
	for l := min(3, len(n)); l > 0; l-- {
		if c := dialCodes[n[:l]]; c != "" {
			return strings.Fields(c)
		}
	}
	return nil
}

// allCountries finds every country of the world by its English and German name.
var allCountries = sync.OnceValue(func() map[string]string {
	out := map[string]string{}
	for a := 'A'; a <= 'Z'; a++ {
		for b := 'A'; b <= 'Z'; b++ {
			code := string([]rune{a, b})
			if r, err := language.ParseRegion(code); err != nil || !r.IsCountry() || r.String() != code || r.Canonicalize() != r {
				continue
			}
			for _, locale := range []string{"en", "de"} {
				if n := key(CountryName(code, locale)); n != "" {
					out[n] = code
				}
			}
		}
	}
	return out
})

// CountryName is the name of a country in the locale (de or en).
func CountryName(code, locale string) string {
	r, err := language.ParseRegion(code)
	if err != nil {
		return ""
	}
	if locale == "de" {
		return display.German.Regions().Name(r)
	}
	return display.English.Regions().Name(r)
}
