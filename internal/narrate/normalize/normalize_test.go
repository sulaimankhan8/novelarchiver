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

// Everyday notation and capitals (notation.go, shortwords.go).
func TestNotation(t *testing.T) {
	cases := []struct{ in, want string }{
		// Capitals: words, not spelled out
		{`I AM so confused.`, `I am so confused.`},
		{`He was MAD.`, `He was mad.`},
		{`Who ATE my pie?`, `Who ate my pie?`},
		{`For the CLAN!`, `For the clan!`},
		{`Lv.99 (MAX)`, `Level ninety-nine, max.`},
		// ... and what stays letters
		{`His ELO is high.`, `His E L O is high.`},
		{`FBI! Open up!`, `F B I! Open up!`},
		{`The PhD student`, `The P H D student.`},
		{`The UN met NATO.`, `The U N met Nato.`},
		{`The US Army came.`, `The U S Army came.`},
		{`Help US!`, `Help us!`},
		{`KAI, run!`, `kai, run!`},
		{`Watch out, KAI!`, `Watch out, kai!`},
		// Times
		{`It's 5 AM.`, `It's five A M.`},
		{`7am sharp`, `seven A M sharp.`},
		{`At 10:30 p.m. we left.`, `At ten thirty P M we left.`},
		{`We met at 5 p.m. It rained.`, `We met at five P M. It rained.`},
		{`from 9am-5pm`, `from nine A M to five P M.`},
		{`I AM 5 years old.`, `I am five years old.`},
		{`I am 7. I am 8 years old.`, `I am seven. I am eight years old.`},
		{`What level 5 am I?`, `What level five am I?`},
		{`[23:59:59]`, `twenty-three hours, fifty-nine minutes, fifty-nine seconds.`},
		{`[00:00:00]`, `zero seconds.`},
		// Numbers, years, Roman numerals
		{`He is ranked No. 1 in the city.`, `He is ranked number one in the city.`},
		{`No. I won't.`, `No. I won't.`},
		{`007`, `zero zero seven.`},
		{`Chapter 05`, `Chapter five.`},
		{`the 1990s`, `the nineteen nineties.`},
		{`the '90s`, `the nineties.`},
		{`He was in his 20s.`, `He was in his twenties.`},
		{`the 2000s`, `the two thousands.`},
		{`2019-2021`, `twenty nineteen to twenty twenty-one.`},
		{`King Louis XIV`, `King Louis the fourteenth.`},
		{`The number XIII appeared.`, `The number thirteen appeared.`},
		{`[VI]`, `six.`},
		{`3D and 5v5`, `three D and five v five.`},
		{`Candidate N128`, `Candidate N one hundred twenty-eight.`},
		// Money and large numbers
		{`I paid $1.2M for it.`, `I paid one point two million dollars for it.`},
		{`It costs $3.50.`, `It costs three dollars and fifty cents.`},
		{`$1`, `one dollar.`},
		{`$0.99`, `ninety-nine cents.`},
		{`$5 million`, `five million dollars.`},
		{`£20 and 5$`, `twenty pounds and five dollars.`},
		{`5k gold`, `five thousand gold.`},
		{`1.2M damage`, `one point two million damage.`},
		{`Class 3B was empty.`, `Class three B was empty.`},
		// Units
		{`It was 5m away.`, `It was five meters away.`},
		{`a 5m wall`, `a five meter wall.`},
		{`He has 5m gold.`, `He has five million gold.`},
		{`Cooldown: 5m`, `Cooldown: five minutes.`},
		{`Duration: 10m 30s`, `Duration: ten minutes thirty seconds.`},
		{`He ran 100m in 9s.`, `He ran one hundred meters in nine seconds.`},
		{`30s later`, `thirty seconds later.`},
		{`With two Rank 9s fighting`, `With two Rank nines fighting.`},
		{`Two 6s and two 40s`, `Two sixes and two forties.`},
		{`60 km/h and 3kg`, `sixty kilometers per hour and three kilograms.`},
		{`He was 5'11" tall.`, `He was five foot eleven tall.`},
		{`a 12" blade`, `a twelve inch blade.`},
		{`"I'm 12" he said.`, `"I'm twelve" he said.`},
		{`It's 30°C outside.`, `It's thirty degrees Celsius outside.`},
		// Fractions and scores
		{`2½ hours`, `two and a half hours.`},
		{`He got 1/2 of the gold.`, `He got one half of the gold.`},
		{`3/4 cup`, `three quarters of a cup.`},
		{`Progress: 1/2`, `Progress: one of two.`},
		{`Health: 50/50`, `Health: fifty of fifty.`},
		{`It's 50/50.`, `It's fifty fifty.`},
		{`open 24/7`, `open twenty-four seven.`},
		// Abbreviations
		{`12 Main St.`, `twelve Main Street.`},
		{`St. Peter smiled.`, `Saint Peter smiled.`},
		{`Alex vs. Garen`, `Alex versus Garen.`},
		{`swords, bows, etc. Each was new.`, `swords, bows, et cetera. Each was new.`},
		{`What the f***?`, `What the fuck?`},
		// Stretched words
		{`Goood! Sooon! Offf! Shooot!`, `Good! Soon! Off! Shoot!`},
		{`Ahhh... Hmmm...`, `Ah... Hm...`},
	}
	for _, c := range cases {
		if got := Text(c.in, Options{}); got != c.want {
			t.Errorf("Text(%q)\n got  %q\n want %q", c.in, got, c.want)
		}
	}
	// A word the novel has a pronunciation for is a word.
	kai := Options{Known: func(w string) bool { return w == "kai" }}
	if got := Text("Where is KAI?", kai); got != "Where is kai?" {
		t.Errorf("a known name: %q", got)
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
