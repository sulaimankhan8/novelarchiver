package normalize

import "strings"

// commonWords are lower-case English words that appear in capitals in novels
// (shouting, emphasis) and must be read as words, not spelled out. It is a
// fallback for when no voice lexicon is loaded (Options.Known).
var commonWords = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(commonWordList) {
		m[w] = true
	}
	return m
}()

const commonWordList = `
a am an and any are as at be but by can did do does done for from get go got had has have he her him
his how i if in is it its let me my no nor not now of off oh ok on one or our out own run say see she
so the to too two up us was we who why yes yet you all ask bad big boy buy cry cut die dog eat end eye
far few fly fun god guy hey hit hot let lie lot low man may men new old put red sad set sit six sky ten
top try use war way win won yay zoo also away back been best body both call came come cool cute dare
dark days dead deal dear done door down each even ever evil face fact fail fall fast fear feel fell
find fine fire five four free full gave girl give glad gods gone good grab half hand hard hate have head
hear heat held hell help here hero hide high hold home hope huge hurt idea into join jump just keep kill
kind knew know last late lead left less life like line live long look lord lose lost loud love made
make many mean meet mind mine miss mom more most move much must name near need next nice nine none once
only open over pain part pass past pick play poor pull push quit rage read real rest rich ride rise risk
room rule safe said same save seen self send ship shut sick side sign slow soon sorry soul stay step
stop such sure take talk tell than that them then they this time told took true turn ugly unit very wait
wake walk want warm wars well went were what when whom wide wife will wind wish with word work yeah year
your zero ahh aah ahem argh arg bah boo duh eek eh gah gasp grr ha hah haha hahaha heh hehe hm hmm hmph
huh mm mmm nah nope oho ooh oops ouch ow oww phew psst shh tch tsk ugh uh uhh um umm wah whoa woah wow
yah yeh yep yikes yo yup ah aw boom bang crash ding dong pop slam snap thud whoosh
again alive angry blood break bring cause chaos check clear close could crazy damn death dream enemy
every fight first great guard hello honey human leave level light magic maybe might money never night
quick quiet ready right shall shoot sorry stand start still stupid sword their there these thing think
those three today under until watch water where which while white whole whose world would wrong young
ice fire wind dark holy void soul mana rank gold iron jade core aura beast demon devil ghost king queen
lady sir boss ally foe hunt dead undead lich orc elf elves dwarf troll gate tower floor dungeon raid
`
