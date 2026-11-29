package lexicon

import "testing"

func TestPinyinRespell(t *testing.T) {
	cases := map[string]string{
		"Xiao":     "Shyow",
		"Yan":      "",
		"Qin":      "Cheen",
		"Zhao":     "Jow",
		"Lingxue":  "Ling-shyweh",
		"Xiaoyan":  "Shyow-yen",
		"Zhou":     "Joh",
		"Cui":      "Tsway",
		"Shixiong": "Shr-shyoong",
	}
	for in, want := range cases {
		got, ok := PinyinRespell(in)
		if want == "" {
			if ok {
				t.Errorf("PinyinRespell(%q) = %q, want no respelling", in, got)
			}
			continue
		}
		if got != want {
			t.Errorf("PinyinRespell(%q) = %q, want %q", in, got, want)
		}
	}
	for _, w := range []string{"Alex", "Soren", "Ethea", "Dante", "Mike", "Arcana", "Lily"} {
		if IsPinyin(w) {
			t.Errorf("IsPinyin(%q) = true", w)
		}
	}
}

func TestRespell(t *testing.T) {
	g := New([]Entry{{Term: "Xiao Yan", Respell: "Shyow Yen"}, {Term: "Ethea", Respell: "Eh-THAY-uh"}}, Starter())
	cases := map[string]string{
		"Xiao Yan drew his qi into his dantian.": "Shyow Yen drew his chee into his dahn-tyen.",
		"Thank you, Tanaka-san.":                 "Thank you, Tanaka-sahn.",
		"He flew to San Francisco.":              "He flew to San Francisco.",
		"Ethea smiled at Soren-nim.":             "Eh-THAY-uh smiled at Soren-neem.",
		"QI flowed.":                             "Chee flowed.",
	}
	for in, want := range cases {
		if got := g.Respell(in); got != want {
			t.Errorf("Respell(%q)\n got  %q\n want %q", in, got, want)
		}
	}
	if _, ok := g.Lookup("DANTIAN"); !ok {
		t.Error("Lookup is case-insensitive")
	}
}

func TestDetect(t *testing.T) {
	sentences := []string{
		"Xiao Yan looked at the sky.",
		"The elder nodded at Xiao Yan.",
		"It was then that Xiao Yan smiled.",
		"Soren checked his Status.",
		"He opened the status window.",
		"Ethea, who was awake now, glanced at Soren.",
		"Thank you, Soren-nim.",
		"Ethea frowned.",
		"\"Soren,\" Ethea said.",
		"His qi surged while Ethea watched.",
	}
	got := Detect(sentences, New(Starter()), DetectOptions{})
	found := map[string]Candidate{}
	for _, c := range got {
		found[c.Term] = c
	}
	if c, ok := found["Xiao"]; !ok || c.Kind != "pinyin" || c.Respell != "Shyow" {
		t.Errorf("Xiao: %+v", c)
	}
	if _, ok := found["Soren"]; !ok {
		t.Error("Soren not detected (the -nim honorific should be split off)")
	}
	if _, ok := found["Ethea"]; !ok {
		t.Error("Ethea not detected")
	}
	if _, ok := found["Status"]; ok {
		t.Error("Status appears in lower case too; not a name")
	}
	if _, ok := found["The"]; ok {
		t.Error("sentence-initial words are not names")
	}
}
