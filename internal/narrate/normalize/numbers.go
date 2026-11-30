package normalize

import (
	"strconv"
	"strings"
)

var ones = []string{"zero", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine",
	"ten", "eleven", "twelve", "thirteen", "fourteen", "fifteen", "sixteen", "seventeen", "eighteen", "nineteen"}
var tens = []string{"", "", "twenty", "thirty", "forty", "fifty", "sixty", "seventy", "eighty", "ninety"}
var scales = []struct {
	v    int64
	name string
}{{1e15, "quadrillion"}, {1e12, "trillion"}, {1e9, "billion"}, {1e6, "million"}, {1e3, "thousand"}}

// Cardinal spells n in words: 120 -> "one hundred twenty".
func Cardinal(n int64) string {
	if n < 0 {
		return "minus " + Cardinal(-n)
	}
	if n < 20 {
		return ones[n]
	}
	var parts []string
	for _, s := range scales {
		if n >= s.v {
			parts = append(parts, under1000(n/s.v)+" "+s.name)
			n %= s.v
		}
	}
	if n > 0 {
		parts = append(parts, under1000(n))
	}
	return strings.Join(parts, " ")
}

func under1000(n int64) string {
	var parts []string
	if n >= 100 {
		parts = append(parts, ones[n/100]+" hundred")
		n %= 100
	}
	if n >= 20 {
		t := tens[n/10]
		if n%10 != 0 {
			t += "-" + ones[n%10]
		}
		parts = append(parts, t)
	} else if n > 0 {
		parts = append(parts, ones[n])
	}
	return strings.Join(parts, " ")
}

var ordinalIrregular = map[string]string{
	"one": "first", "two": "second", "three": "third", "five": "fifth", "eight": "eighth",
	"nine": "ninth", "twelve": "twelfth",
}

// Ordinal spells n as an ordinal: 21 -> "twenty-first".
func Ordinal(n int64) string {
	c := Cardinal(n)
	// Change only the last word (after a space or hyphen).
	cut := strings.LastIndexAny(c, " -")
	head, last := "", c
	if cut >= 0 {
		head, last = c[:cut+1], c[cut+1:]
	}
	if w, ok := ordinalIrregular[last]; ok {
		return head + w
	}
	if strings.HasSuffix(last, "y") {
		return head + strings.TrimSuffix(last, "y") + "ieth"
	}
	return head + last + "th"
}

// Year spells a year the way people say it: 1998 -> "nineteen ninety-eight",
// 2005 -> "two thousand five", 2024 -> "twenty twenty-four".
func Year(n int64) string {
	if n < 1000 || n > 9999 {
		return Cardinal(n)
	}
	hi, lo := n/100, n%100
	switch {
	case n%1000 == 0 || (n >= 2000 && n < 2010):
		return Cardinal(n)
	case lo == 0:
		return Cardinal(hi) + " hundred"
	case lo < 10:
		return Cardinal(hi) + " oh " + ones[lo]
	}
	return Cardinal(hi) + " " + Cardinal(lo)
}

// digitsWords reads a digit string one digit at a time: "05" -> "zero five".
func digitsWords(s string) string {
	var parts []string
	for _, r := range s {
		if r >= '0' && r <= '9' {
			parts = append(parts, ones[r-'0'])
		}
	}
	return strings.Join(parts, " ")
}

// numberWords spells a matched number token: "1,250" "3.5" "007".
func numberWords(tok string) string {
	tok = strings.ReplaceAll(tok, ",", "")
	intPart, frac, hasFrac := strings.Cut(tok, ".")
	var out string
	if len(intPart) > 15 || len(intPart) > 2 && strings.HasPrefix(intPart, "00") { // "007"
		out = digitsWords(intPart)
	} else if n, err := strconv.ParseInt(intPart, 10, 64); err == nil {
		out = Cardinal(n)
	} else {
		out = digitsWords(intPart)
	}
	if hasFrac && frac != "" {
		out += " point " + digitsWords(frac)
	}
	return out
}
