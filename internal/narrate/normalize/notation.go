package normalize

import (
	"regexp"
	"strconv"
	"strings"
)

// Everyday notation a voice reads badly: times, money, units, decades,
// fractions and abbreviations. These run before the LitRPG rules, which
// would take "24/7" for a score and "#" or "-" for signs.

// vulgar writes out ½ and friends before Unicode cleanup turns "2½" into
// "21⁄2".
var vulgar = map[rune]string{'½': "half", '⅓': "third", '⅔': "two thirds", '¼': "quarter", '¾': "three quarters",
	'⅕': "fifth", '⅛': "eighth"}

func vulgarFractions(s string) string {
	if !strings.ContainsAny(s, "½⅓⅔¼¾⅕⅛") {
		return s
	}
	var b strings.Builder
	digit := false
	for _, r := range s {
		w, ok := vulgar[r]
		switch {
		case !ok:
			b.WriteRune(r)
		case strings.Contains(w, " "): // two thirds, three quarters
			if digit {
				b.WriteString(" and ")
			}
			b.WriteString(w)
		case digit:
			b.WriteString(" and a " + w)
		default:
			b.WriteString("one " + w)
		}
		digit = r >= '0' && r <= '9'
	}
	return b.String()
}

var (
	timeRe = regexp.MustCompile(`\b(1[0-2]|0?[1-9])(?:[:.]([0-5]\d))?\s?([AaPp])\.?[Mm]\b(\.?)(\s+[A-Z])?`)
	// "9am-5pm", "9-5 pm"
	timeSpan = regexp.MustCompile(`\b(\d{1,2}(?::\d\d)?(?:\s?[AaPp]\.?[Mm]\.?)?)\s?[-–—]\s?(\d{1,2}(?::\d\d)?\s?[AaPp]\.?[Mm]\b)`)
	timerRe  = regexp.MustCompile(`\b(\d{1,3}):([0-5]\d):([0-5]\d)\b`)
	noRe     = regexp.MustCompile(`\b(N[oO]|no)\.\s?(\d)`)
	decadeRe = regexp.MustCompile(`\b(1\d|20)(\d0)'?s\b`)
	// "the 90s", "his 20s", "mid-30s", "'80s"; a bare "30s" is seconds.
	tensRe = regexp.MustCompile(`(?i)(\b(?:the|his|her|their|my|your|our|its|early|mid|late)[\s-]+(?:(?:early|mid|late)[\s-]+)?'?|(?:^|\s)')([2-9]0)'?s\b`)

	moneyRe      = regexp.MustCompile(`([$£€¥₩₹])\s?(\d[\d,]*(?:\.\d+)?)(?:\s?([kKmMbB]|mn|bn)\b|\s(hundred|thousand|million|billion|trillion)\b)?`)
	moneyAfterRe = regexp.MustCompile(`(\d)\s?([$£€])(\W|$)`)
	// "10K gold", "1.2M damage", but not "Class 3B".
	scaleRe = regexp.MustCompile(`(\b[A-Za-z]+[\s-]+)?\b(\d[\d,]*(?:\.\d+)?)(k|K|M|B)\b`)
	// Lower-case m is metres unless it counts something.
	millionRe = regexp.MustCompile(`\b(\d[\d,]*(?:\.\d+)?)m (gold|coins?|dollars|credits|damage|HP|EXP|XP|points|people|views|followers|players|users|yuan|won|yen|years)\b`)

	degreesRe = regexp.MustCompile(`(\d)\s?°\s?(?:([CF])\b)?`)
	feetRe    = regexp.MustCompile(`\b(\d{1,2})'\s?(\d{1,2})(?:"|''|\b)`)
	feetOnly  = regexp.MustCompile(`\b(\d{1,3})' (tall|long|high|wide|deep)\b`)
	inchRe    = regexp.MustCompile(`\b(\d{1,3}(?:\.\d+)?)" ([a-z])`)

	// A unit right after its number, or after one space where the unit
	// can't be anything else.
	unitRe     = regexp.MustCompile(`(\b(?:[Aa]n?) )?\b(\d[\d,]*(?:\.\d+)?)(?:\s?(km/h|kmph|kph|mph|m/s|km|kg|cm|mm|ml|lbs?|ft|mins?|hrs?|secs?)|(m|h|g))\b(\.?)`)
	durationRe = regexp.MustCompile(`(?i)\b(?:cooldown|duration|timer|time (?:left|remaining|limit)|remaining time|lasts)\b|\d\s?h(?:rs?)?\s+\d+\s?m\b|\d\s?m\s+\d+\s?s\b`)

	// "9s" is seconds only where time is meant ("in 9s", "30s later", a
	// cooldown); otherwise it's more than one 9 ("two Rank 9s").
	secondsRe = regexp.MustCompile(`(?i)(\b(?:in|for|after|within|every|under|last|lasts|lasted|took|takes|wait|waited|another|about|around|[mh\d])\s)?\b(\d+(?:\.\d+)?)s\b(\s(?:later|left|remaining|ago|cooldown)\b)?`)

	fractionRe = regexp.MustCompile(`\b([1-9])/(2|3|4|5|8|10) (of (?:the|a|an|his|her|its|their|my|your|our|it|all|them)|cup|full|empty|done|finished)\b`)
	fiftyRe    = regexp.MustCompile(`(\b(?:[Aa]|[Ww]as|[Ii]s|[Ii]t's|[Gg]o|[Ss]plit|[Ss]plit it) )50/50(\W|$)`)
	yearSpanRe = regexp.MustCompile(`\b(1[5-9]\d\d|20\d\d)\s?[-–—]\s?(1[5-9]\d\d|20\d\d)\b`)

	// "12 Main St." is a street; "St. Peter" is a saint.
	streetRe = regexp.MustCompile(`\b(\d+(?:st|nd|rd|th)?(?: [A-Z][a-z]+)*|\d+(?:st|nd|rd|th)) St\b\.?`)
	saintRe  = regexp.MustCompile(`\bSt\. ?([A-Z][a-z])`)

	// "King Louis XIV" is "Louis the fourteenth".
	regnalRe = regexp.MustCompile(`\b((?:King|Queen|Emperor|Empress|Pope|Tsar|Kaiser|Sultan|Henry|Louis|Edward|Richard|Charles|George|Elizabeth)(?: [A-Z][a-z]+)?) (X{0,2}(?:IX|IV|VI{0,3}|I{2,3})|X{1,2}I?)\b`)
	// A longer numeral can stand alone ("the number XIII"); a short one only
	// as the whole line ("[VI]"), since "VI" and "XX" turn up as other things.
	romanAlone = regexp.MustCompile(`\b(X{0,2}(?:VII|VIII|III)|X{1,2}(?:IX|IV|V|VI|I))\b`)
	romanLine  = regexp.MustCompile(`^([\s\[(<"]*)(II|IV|VI|IX|XI|XX)([\s\])>".]*)$`)

	abbrevRe = regexp.MustCompile(`(?i)(^|[\s("])(e\.g\.|i\.e\.|etc\.|vs\.?|approx\.)(,|\s+(?-i:[A-Z]))?`)

	bareStars = regexp.MustCompile(`\b([FfSsAaBb])([*#@$%]{2,4})(\W|$)`)
)

var unitNames = map[string][2]string{
	"km/h": {"kilometer per hour", "kilometers per hour"}, "kmph": {"kilometer per hour", "kilometers per hour"},
	"kph": {"kilometer per hour", "kilometers per hour"}, "mph": {"mile per hour", "miles per hour"},
	"m/s": {"meter per second", "meters per second"},
	"km":  {"kilometer", "kilometers"}, "kg": {"kilogram", "kilograms"}, "cm": {"centimeter", "centimeters"},
	"mm": {"millimeter", "millimeters"}, "ml": {"milliliter", "milliliters"}, "lb": {"pound", "pounds"},
	"lbs": {"pound", "pounds"}, "ft": {"foot", "feet"}, "min": {"minute", "minutes"}, "mins": {"minute", "minutes"},
	"hr": {"hour", "hours"}, "hrs": {"hour", "hours"}, "sec": {"second", "seconds"}, "secs": {"second", "seconds"},
	"m": {"meter", "meters"}, "h": {"hour", "hours"}, "g": {"gram", "grams"},
}

var currencies = map[string][4]string{ // one, many, one part, many parts
	"$": {"dollar", "dollars", "cent", "cents"}, "£": {"pound", "pounds", "penny", "pence"},
	"€": {"euro", "euros", "cent", "cents"}, "¥": {"yen", "yen"}, "₩": {"won", "won"}, "₹": {"rupee", "rupees"},
}

var scaleNames = map[string]string{"k": "thousand", "m": "million", "mn": "million", "b": "billion", "bn": "billion"}

// labelled are words whose number has a letter after it: "Class 3B".
var labelled = map[string]bool{"class": true, "room": true, "apartment": true, "apt": true, "unit": true, "seat": true,
	"gate": true, "block": true, "flat": true, "suite": true, "section": true, "building": true, "grade": true,
	"table": true, "bay": true, "sector": true, "type": true, "model": true, "row": true, "floor": true, "locker": true,
	"platform": true, "exit": true, "area": true, "zone": true, "lot": true, "plan": true, "phase": true}

var fractionNames = map[string][2]string{"2": {"half", "halves"}, "3": {"third", "thirds"}, "4": {"quarter", "quarters"},
	"5": {"fifth", "fifths"}, "8": {"eighth", "eighths"}, "10": {"tenth", "tenths"}}

var decadeNames = map[string]string{"10": "tens", "20": "twenties", "30": "thirties", "40": "forties", "50": "fifties",
	"60": "sixties", "70": "seventies", "80": "eighties", "90": "nineties"}

// plural makes spelled-out numbers more than one: "nines", "sixes",
// "forties".
func plural(words string) string {
	switch {
	case strings.HasSuffix(words, "x"):
		return words + "es"
	case strings.HasSuffix(words, "y"):
		return strings.TrimSuffix(words, "y") + "ies"
	}
	return words + "s"
}

// subst is ReplaceAllStringFunc with the match's groups.
func subst(re *regexp.Regexp, s string, f func(m []string) string) string {
	return re.ReplaceAllStringFunc(s, func(m string) string { return f(re.FindStringSubmatch(m)) })
}

func notation(s string) string {
	if !strings.ContainsAny(s, "0123456789") {
		return abbreviations(s)
	}
	number := func(t string) int64 {
		n, _ := strconv.ParseInt(t, 10, 64)
		return n
	}
	s = subst(timerRe, s, func(m []string) string {
		var parts []string
		for i, unit := range []string{"hour", "minute", "second"} {
			if n := number(m[i+1]); n == 1 {
				parts = append(parts, "1 "+unit)
			} else if n > 1 {
				parts = append(parts, strconv.FormatInt(n, 10)+" "+unit+"s")
			}
		}
		if parts == nil {
			return "0 seconds"
		}
		return strings.Join(parts, ", ")
	})
	s = timeSpan.ReplaceAllString(s, "$1 to $2")
	s = subst(timeRe, s, func(m []string) string {
		if m[3] == "a" && m[4] == "" && strings.TrimSpace(m[5]) == "I" {
			return m[0] // "What level 5 am I?"
		}
		out := Cardinal(number(m[1]))
		switch n := number(m[2]); {
		case n >= 10:
			out += " " + Cardinal(n)
		case n > 0:
			out += " oh " + Cardinal(n)
		}
		out += " " + strings.ToUpper(m[3]) + " M"
		if m[5] != "" {
			out += m[4] + m[5] // "at 5 p.m. It rained": the stop ends the sentence too
		}
		return out
	})
	s = noRe.ReplaceAllString(s, "number $2")
	s = subst(decadeRe, s, func(m []string) string {
		switch {
		case m[2] != "00":
			return Cardinal(number(m[1])) + " " + decadeNames[m[2]]
		case m[1] == "20":
			return "two thousands"
		}
		return Cardinal(number(m[1])) + " hundreds"
	})
	s = subst(tensRe, s, func(m []string) string {
		return strings.TrimSuffix(m[1], "'") + decadeNames[m[2]]
	})
	s = subst(yearSpanRe, s, func(m []string) string {
		return Year(number(m[1])) + " to " + Year(number(m[2]))
	})
	s = subst(moneyRe, s, func(m []string) string {
		c, amount := currencies[m[1]], m[2]
		if m[3] != "" || m[4] != "" {
			return amount + " " + scaleNames[strings.ToLower(m[3])] + m[4] + " " + c[1]
		}
		whole, part, _ := strings.Cut(amount, ".")
		name := c[1]
		if whole == "1" && number(part) == 0 {
			name = c[0]
		}
		if len(part) != 2 || c[2] == "" {
			return amount + " " + name
		}
		cents := strconv.FormatInt(number(part), 10) + " " + c[3]
		if number(part) == 1 {
			cents = "1 " + c[2]
		}
		switch {
		case number(part) == 0:
			return whole + " " + name
		case whole == "0":
			return cents
		case whole == "1":
			name = c[0]
		}
		return whole + " " + name + " and " + cents
	})
	s = subst(moneyAfterRe, s, func(m []string) string { return m[1] + " " + currencies[m[2]][1] + m[3] })
	s = subst(scaleRe, s, func(m []string) string {
		if labelled[strings.ToLower(strings.Trim(m[1], " -"))] {
			return m[1] + m[2] + " " + m[3]
		}
		return m[1] + m[2] + " " + scaleNames[strings.ToLower(m[3])]
	})
	s = millionRe.ReplaceAllString(s, "$1 million $2")
	s = subst(degreesRe, s, func(m []string) string {
		return m[1] + " degrees" + map[string]string{"C": " Celsius", "F": " Fahrenheit"}[m[2]] + " "
	})
	s = feetRe.ReplaceAllString(s, "$1 foot $2")
	s = feetOnly.ReplaceAllString(s, "$1 feet $2")
	if strings.Count(s, `"`)%2 == 1 { // not `"I'm 12" he said`
		s = inchRe.ReplaceAllString(s, "$1 inch $2")
	}
	duration := durationRe.MatchString(s)
	s = subst(unitRe, s, func(m []string) string {
		unit := m[3] + m[4]
		names := unitNames[unit]
		if unit == "m" && duration {
			names = unitNames["min"]
		}
		name := names[1]
		if m[1] != "" || m[2] == "1" { // "a 5m wall", "1km"
			name = names[0]
		}
		stop := m[5]
		if strings.HasPrefix(unit, "lb") || unit == "ft" || len(unit) >= 3 {
			stop = "" // the abbreviation's own full stop
		}
		return m[1] + m[2] + " " + name + stop
	})
	s = subst(secondsRe, s, func(m []string) string {
		switch {
		case m[1] == "" && m[3] == "" && !duration:
			return plural(numberWords(m[2]))
		case m[2] == "1":
			return m[1] + "1 second" + m[3]
		}
		return m[1] + m[2] + " seconds" + m[3]
	})
	s = subst(fractionRe, s, func(m []string) string {
		top, bottom := number(m[1]), number(m[2])
		if top >= bottom {
			return m[0]
		}
		name := fractionNames[m[2]][1]
		if top == 1 {
			name = fractionNames[m[2]][0]
		}
		return Cardinal(top) + " " + name + " " + strings.Replace(m[3], "cup", "of a cup", 1)
	})
	s = strings.ReplaceAll(s, "24/7", "twenty-four seven")
	s = fiftyRe.ReplaceAllString(s, "${1}fifty fifty$2") // not "Health: 50/50"
	return abbreviations(s)
}

func abbreviations(s string) string {
	s = subst(regnalRe, s, func(m []string) string {
		if n := roman(m[2]); n > 1 {
			return m[1] + " the " + Ordinal(int64(n))
		}
		return m[0]
	})
	s = subst(romanLine, s, func(m []string) string { return m[1] + strconv.Itoa(roman(m[2])) + m[3] })
	s = streetRe.ReplaceAllString(s, "$1 Street")
	s = saintRe.ReplaceAllString(s, "Saint $1")
	s = subst(abbrevRe, s, func(m []string) string {
		switch strings.TrimSuffix(strings.ToLower(m[2]), ".") {
		case "e.g":
			return m[1] + "for example" + m[3]
		case "i.e":
			return m[1] + "that is" + m[3]
		case "vs":
			return m[1] + "versus" + m[3]
		case "approx":
			return m[1] + "approximately" + m[3]
		}
		if strings.TrimSpace(m[3]) != m[3] {
			return m[1] + "et cetera." + m[3] // it ended the sentence too
		}
		return m[1] + "et cetera" + m[3]
	})
	return subst(bareStars, s, func(m []string) string {
		// Only the first letter left ("f***"), with the right number of stars.
		words := map[string]string{"f3": "fuck", "s3": "shit", "a2": "ass", "b4": "bitch"}
		w := words[strings.ToLower(m[1])+strconv.Itoa(len(m[2]))]
		if w == "" {
			return m[0]
		}
		if m[1] == strings.ToUpper(m[1]) {
			w = strings.ToUpper(w[:1]) + w[1:]
		}
		return w + m[3]
	})
}

// standaloneRoman reads numerals with nothing before them to say they're
// numbers: "the number XIII".
func standaloneRoman(s string) string {
	return subst(romanAlone, s, func(m []string) string { return strconv.Itoa(roman(m[1])) })
}

func roman(t string) int {
	val := map[byte]int{'I': 1, 'V': 5, 'X': 10}
	n := 0
	for i := 0; i < len(t); i++ {
		if v := val[t[i]]; i+1 < len(t) && v < val[t[i+1]] {
			n -= v
		} else {
			n += v
		}
	}
	return n
}
