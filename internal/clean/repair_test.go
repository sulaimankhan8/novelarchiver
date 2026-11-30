package clean

import (
	"strings"
	"testing"
)

// Each case is a paragraph as a site with cut tags sends it (see
// repair.go), and what a reader should get.
var cutParagraphs = []struct{ name, in, want string }{
	{"an annotated sentence",
		`<p>The lamp went out.1"&gt; &lt;anno data-annotation-id="a-1" data-title="The lamp went out."&gt;The lamp went out.<sup>1</sup>&lt;/anno&gt;</p>`,
		`<p> The lamp went out.</p>`},
	{"annotated speech, with quotes inside the title",
		`<p>"Who's there?"1"&gt; &lt;anno data-annotation-id="a-2" data-title=""Who's there?""&gt;"Who's there?"<sup>1</sup>&lt;/anno&gt;</p>`,
		`<p> &#34;Who&#39;s there?&#34;</p>`},
	{"a sentence ending in a number keeps it",
		`<p>He was 212"&gt; &lt;anno data-annotation-id="a-3" data-title="He was 21"&gt;He was 21<sup>2</sup>&lt;/anno&gt;</p>`,
		`<p> He was 21</p>`},
	{"the plain annotations tag",
		`<p>Mira: (^o^)"&gt; &lt;annotations &gt;Mira: (^o^)&lt;/annotations&gt;</p>`,
		`<p> Mira: (^o^)</p>`},
	{"an arrow in a System line, which is a System line again",
		`<p> Steel Skin (B)]"&gt; [2. Iron Skin (C) -&gt; Steel Skin (B)]</p>`,
		`<p class="sys"> [2. Iron Skin (C) -&gt; Steel Skin (B)]</p>`},
	{"two arrows: cut at the first",
		`<p> B -&gt; A]"&gt; [Rank: C -&gt; B -&gt; A]</p>`,
		`<p class="sys"> [Rank: C -&gt; B -&gt; A]</p>`},
	{"a face whose brackets the copy lost",
		`<p>__)!"&gt; (__&gt;__)!</p>`,
		`<p> (__&gt;__)!</p>`},
	{"formatting in the real text stays",
		`<p> very strong now."&gt; Weak -&gt; <em>very</em> strong now.</p>`,
		`<p> Weak -&gt; <em>very</em> strong now.</p>`},
	{"an annotation on part of a sentence, with no repeat",
		`<p>She drew the &lt;anno data-annotation-id="a-4" data-title="dao"&gt;dao<sup>3</sup>&lt;/anno&gt; and waited.</p>`,
		`<p>She drew the dao and waited.</p>`},
}

func TestCutParagraphsInNewChapters(t *testing.T) {
	for _, c := range cutParagraphs {
		got := Chapter(`<p>Before.</p>`+c.in+`<p>After.</p>`, "", "").HTML
		if want := `<p>Before.</p>` + c.want + `<p>After.</p>`; got != want {
			t.Errorf("%s\n got  %s\n want %s", c.name, got, want)
		}
	}
}

func TestCutParagraphsInSavedChapters(t *testing.T) {
	for _, c := range cutParagraphs {
		// As Chapter used to save it: quotes and apostrophes as entities.
		head, rest, _ := strings.Cut(c.in, ">")
		rest = strings.NewReplacer(`"`, "&#34;", "'", "&#39;").Replace(rest)
		saved := `<h1 class="ch-title">Chapter 1</h1>` + "\n" + `<p>Before.</p>` + head + ">" + rest + `<p>After.</p>`
		got := Saved(saved)
		if want := `<h1 class="ch-title">Chapter 1</h1>` + "\n" + `<p>Before.</p>` + c.want + `<p>After.</p>`; got != want {
			t.Errorf("%s\n got  %s\n want %s", c.name, got, want)
		}
		if again := Saved(got); again != got {
			t.Errorf("%s: repairing twice changes it: %s", c.name, again)
		}
	}
}

// Text that only looks like the damage is the story's.
func TestRepairLeavesTheStoryAlone(t *testing.T) {
	for _, p := range []string{
		`<p class="sys">&lt; Level Up! &gt;</p>`,
		`<p class="sys">&lt;System&gt;</p>`,
		`<p>[Iron Skin (C) -&gt; Steel Skin (B)]</p>`,
		`<p>He typed &#34;x&#34;&gt; and pressed enter.</p>`,                 // not a repeat
		`<p>The sign read &#34;Exit&#34;&gt; A long hall -&gt; Exit</p>`,     // words would be lost
		`<p>Steel Skin&#34;&gt; [Iron Skin -&gt; Steel Skin, at last]</p>`,   // close, but not the same
		`<p>She wrote &lt;anno&gt; on the board.</p>`,                        // half a pair
		`<p>The &lt;annotated&gt; edition, and &lt;/b&gt; too.</p>`,          // other tags
		`<p><em>Steel&#34;&gt; Iron -&gt;</em> Steel</p>`,                    // can't be cut cleanly
		`<p>&lt;anno data-title=&#34;&#34;&gt;<sup>1</sup>&lt;/anno&gt;</p>`, // nothing would be left
		`<p>Plain text.</p>`,
	} {
		if got := Saved(p); got != p {
			t.Errorf("changed\n from %s\n to   %s", p, got)
		}
	}
}
