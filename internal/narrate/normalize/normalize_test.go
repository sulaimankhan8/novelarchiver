package normalize

import "testing"

func TestText(t *testing.T) {
	cases := []struct{ in, want string }{
		// LitRPG notation
		{"Lv. 45", "Level forty-five."},
		{"He reached Lv45 today.", "He reached Level forty-five today."},
		{"STR: 15 → 17", "Strength: fifteen to seventeen."},
		{"+5 AGI", "plus five Agility."},
		{"HP 120/150", "H P one hundred twenty of one hundred fifty."},
		{"S-Rank hunter", "S rank hunter."},
		{"Strength - 1", "Strength: one."},
		{"Magic - (N/A)", "Magic: none."},
		{"Skills: (N/A)", "Skills: none."},
		{"AP - 0", "A P: zero."},
		{"< Taunt [EX] activated! >", "Taunt E X activated!"},
		{"[Level Up!]", "Level Up!"},
		{"< Synchronization Rate increased by 12% >", "Synchronization Rate increased by twelve percent."},
		{"Passive: While fighting to protect a party member below 50% HP, gain +10% Attack Speed.",
			"Passive: While fighting to protect a party member below fifty percent H P, gain plus ten percent Attack Speed."},
		{"Rewards: +10 Level Up, +200 Magic Stat.", "Rewards: plus ten Level Up, plus two hundred Magic Stat."},
		{"Fireball III", "Fireball three."},
		{"< Yes / No >", "Yes or No."},
		{"He dealt 1,250 damage.", "He dealt one thousand two hundred fifty damage."},
		{"It was 3.5 meters away.", "It was three point five meters away."},
		{"She came 1st and he came 22nd.", "She came first and he came twenty-second."},
		{"x2 damage", "times two damage."},
		// Decorations
		{"(૭ ｡•̀ ᵕ •́｡ )૭", ""},
		{`"<(˶ᵔᵕᵔ˶)>"`, ""},
		{"Dim Dim: (*_*)7 Dim Dim!", "Dim Dim: Dim Dim!"},
		{"Dim Dim: T___T Wuwuwu!", "Dim Dim: Wuwuwu!"},
		{"════════════════", ""},
		{"*Poke* *Poke*", "Poke Poke."},
		{`"(Expectant Soren)"`, `"Expectant Soren."`},
		{"Dim Dim~", "Dim Dim."},
		// Capitals
		{`"YES! IT MOVED MY BOWELS!" the teenage boy shouted back.`, `"yes! it moved my bowels!" the teenage boy shouted back.`},
		{"Remember... ANY FAVOR.", "Remember... any favor."},
		{"He played ELO every night.", "He played E L O every night."},
		{"The NPC smiled.", "The N P C smiled."},
		{"A PvP match.", "A P V P match."},
		{"[SIMP CANNON VERSION 2. FIRING!]", "simp cannon version two. firing!"},
		{"NOTHING happened.", "nothing happened."},
		{`"AGH!"`, `"agh!"`},
		{"ELO!", "elo!"},
		// Repeats and punctuation
		{`"YEEEEEEEEEES!" Alex shouted.`, `"yes!" Alex shouted.`},
		{`"AAAAAARGHHHH!" she shrieked.`, `"argh!" she shrieked.`},
		{"What?!?! No!!!!", "What?! No!"},
		{"Wait.....", "Wait..."},
		{"He paused—then ran.", "He paused, then ran."},
		{"he was f*cked. Really f**cked.", "he was fucked. Really fucked."},
		{"- Veil of the Night", "Veil of the Night."},
		{"Primary Affinity: ICE", "Primary Affinity: ice."},
		{"[Rank: 7th Circle [Crippled / Regressed]]", "Rank: seventh Circle, Crippled or Regressed."},
		// Quotes normalised
		{"It’s “fine”.", `It's "fine".`},
		{"(A/N: A Glass Cannon is frail.)", "Author's note: A Glass Cannon is frail."},
	}
	for _, c := range cases {
		if got := Text(c.in, Options{}); got != c.want {
			t.Errorf("Text(%q)\n got  %q\n want %q", c.in, got, c.want)
		}
	}
}

func TestTitle(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Chapter 300: The Superior Race [Part 2]", "Chapter three hundred. The Superior Race, part two."},
		{"Chapter 100: Spoils of Survival [1]", "Chapter one hundred. Spoils of Survival, part one."},
		{"Chapter 5", "Chapter five."},
	}
	for _, c := range cases {
		if got := Title(c.in, Options{}); got != c.want {
			t.Errorf("Title(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestNumbers(t *testing.T) {
	cases := map[int64]string{0: "zero", 7: "seven", 21: "twenty-one", 100: "one hundred", 120: "one hundred twenty",
		1000: "one thousand", 1001: "one thousand one", 1500000: "one million five hundred thousand"}
	for n, want := range cases {
		if got := Cardinal(n); got != want {
			t.Errorf("Cardinal(%d) = %q, want %q", n, got, want)
		}
	}
	ord := map[int64]string{1: "first", 2: "second", 3: "third", 12: "twelfth", 20: "twentieth", 21: "twenty-first", 100: "one hundredth"}
	for n, want := range ord {
		if got := Ordinal(n); got != want {
			t.Errorf("Ordinal(%d) = %q, want %q", n, got, want)
		}
	}
	years := map[int64]string{1998: "nineteen ninety-eight", 2005: "two thousand five", 2024: "twenty twenty-four", 1900: "nineteen hundred", 1905: "nineteen oh five"}
	for n, want := range years {
		if got := Year(n); got != want {
			t.Errorf("Year(%d) = %q, want %q", n, got, want)
		}
	}
}
