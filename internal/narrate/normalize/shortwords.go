package normalize

import "strings"

// Only capital words of two to four letters are ever spelled out, so this
// list of short English words is what tells "He was MAD" from "his ELO".
// It is written for the app: words of that length used in lower case in
// several novels, reviewed by hand, and other common ones. Left out are
// words that in capitals are nearly always an abbreviation (RIP, EX, OP).
func init() {
	for _, w := range strings.Fields(shortWordList) {
		commonWords[w] = true
	}
}

const shortWordList = `
able abet ably abs ace ache achy acid acne acre act acts add adds ado ads afar age aged ages ago aha ahoy aid
aide aids aim aims air airs akin alas ale alms aloe alto amen amid amok amps anew ant ante anti ants ape
apes apex apt aqua arc arch arcs area arid arm arms army arse art arts ash ask asks ass ate atom atop aunt
auto avid awe awed awry axe axes axis axle babe baby bade bag bags bail bait bake bald ball balm ban band
bane bank bans bar barb bare bark barn bars base bash bask bass bast bat bath bats bawl bay bays bead beak
beam bean bear beat beau bed beds bee beef beep beer bees beet beg begs bell belt bend bent bet bets bias
bib bid bike bile bill bin bind bins bird bit bite bits blab bled blew blip blob blot blow blue blur boar
boat bode bog boil bold bolt bomb bond bone bony book boom boon boot bore born boss bout bow bowl bows box
boys bra brag brat bray bred brew brim bro bros brow bud buds buff bug bugs bulk bull bum bump bun bunk
buns buoy burn burp bury bus bush busy butt buys buzz bye byte cab cabs cafe cage cake calf calm camp cane
cans cap cape caps car card care carp cars cart case cash cask cast cats cave cede cell chap char chat
chef chew chic chin chip chop chug cite city clad clam clan clap claw clay clip clog clot club clue coal
coat cobs cock cod code coil coin coke cold colt coma comb cone cons cook coop cop cope cops copy cord
core cork corn cost cosy cot coup cove cow cows coy cozy crab cram crap crew crib crow crux cub cube cubs
cue cues cuff cult cup cups curb cure curl curt cusp cuts cyst dab dad dads dais dame damp dams dart dash
data date dawn day daze debt deck deed deem deep deer deft defy deli dent deny desk dew dial dice dick
died dies diet dig digs dim dime dine dip dips dire dirt disc dish dive dock doe dogs dojo dole doll dolt
dome doom dope dork dorm dose dot dots dove doze drab drag drat draw drew drip drop drug drum dry dual dub
duck dud dude due duel dues duet duke dull dumb dump dung duo dusk dust duty dye dyed ear earl earn ears
ease east easy eats ebb echo edge eel egg eggs ego else emit ends envy eon eons epic era eras ergo etch
ewe exam exit eyed eyes fab fad fade fair fake fame fan fang fans fare farm fart fat fate fawn feat fed
fee feed fees feet felt fend fern feud fib fig file fill film fin fins fir firm fish fist fit fits fix
flag flap flat flaw flax flea fled flee flew flex flip flog flop flow flux foam foes fog foil fold folk
fond font food fool foot ford fore fork form fort foul fox foxy fray fret frog fry fuck fuel fume fund
funk fur fury fuse fuss gain gait gala gale gall game gang gap gape gaps garb gas gash gate gawk gaze gear
gel gem gems gene germ gets gift gig gill gist glee glow glue glum gnat gnaw goad goal goat goes golf gore
gory gosh goth gown gram gray grew grey grid grim grin grip grit grow grub gulp gum guru gush gust gut
guts guys gym hack hag hail hair hale hall halo halt ham hang hare harm harp hash hat hats haul hawk hay
haze hazy heal heap heck heed heel heft heir helm hem hen hens herb herd hers hex hey hi hid hike hill
hilt hind hint hip hips hire hiss hits hive hog hole hone hood hoof hook hoop hoot hop hops horn hose host
hour howl hub hue huff hug hugs hulk hull hum hump hung hunk hurl hush husk hut huts hymn hype icon icy
idle idly idol ilk ill imp imps inch ink inn inns ion ions iris isle itch item ivy jab jabs jail jam jar
jaw jaws jay jazz jeer jerk jest jet jets jig jinx job jobs jog joke jolt jot joy joys junk jury jut keel
keen kegs kelp kept key keys kick kid kids kiln kilt kin kiss kite kits knee knit knob knot koi lab labs
lace lack lad lads laid lair lake lamb lame lamp land lane lap laps lard lark lash lass lava law lawn laws
lax lay lazy lead leaf leak lean leap led leek leer leg legs lend lens lent lest levy lewd liar lice lick
lid lids lied lies lieu lift lily limb lime limo limp link lint lion lip lips lisp list lit load loaf loan
lobe lock loft log logo logs loin lone loop loot lore loss lots lout luck lull lump lung lure lurk lush
lust lute lynx lyre mace mad mage maid mail maim main male mall malt mama mane map maps mare mark mash
mask mass mat mate math mats maul max maze mead meal meat meek meet mega melt memo mend menu meow mere
mesh mess met meta mice mild mile milk mill mime min mini mink mint mire mist mite mitt mix moan moat mob
mobs mock mode mold mole moms monk mood moon moot mop mope moss moth mow muck mud muff mug mule mull mums
muse mush musk mute mutt myth nab nag nail name nap nape naps navy nay neat neck neon nerd nest net nets
newt nick nip nod node nods non noob noon norm nose nosy note noun nova nude nuke null numb nun nuns nut
nuts oaf oak oar oars oath oats obey odd odds ode odor oil oils oily oink okay omen omit ones onto onus
oof ooze opal opt oral orb orbs ore ores ours oust oval oven owe owed owes owl owls oxen pace pack pact
pad pads page paid pail pair pale palm pan pane pang pans pant papa pare park paste pat path pats paw pawn
paws pay pays pea peak pear peas peck pee peek peel peep peer peg pegs pelt pen pens pent per perk pest
pet pets pew pick pie pier pies pig pigs pike pile pill pimp pin pine ping pink pins pint pipe piss pit
pith pits pity plan plea plop plot plow ploy plug plum plus pod pods poem poet poke pole poll polo pond
pony poof poop pope pore pork porn port pose posh post pot pots pour pout pray prep prey prod prom prop
pros pry pub pubs puff pug puke pulp puma pump pun punk puns puny pup pups pure purr pus puts quiz race
rack raft rags raid rail rain rake ram ramp rams ran rang rant rap rape rare rash rasp rat rate rats rave
raw ray rays raze reap rear redo reed reef reek reel rein rely rend rent rib ribs rice rid riff rift rig
rim rims rind ring rink riot ripe rite road roam roar rob robe robs rock rod rode rods role roll romp roof
rook root rope rose rosy rot rots rout rove row rows rub rubs ruby rude ruin rum rump rune rung runs runt
ruse rush rust rye sack saga sage sail sake sale salt sand sane sang sank sap sash sass sat saw says scab
scam scan scar scum seal seam sear seas seat sect seed seek seem seen seep sees sell semi send sent sets
sew sewn sexy sham shed shin shit shoe shoo shop shot show shun shy sift sigh silk silo sin sing sink sins
sip sips sir sire sis site sits size skew ski skid skim skin skip slab slag slap slay sled slew slid slim
slip slit slob slot slug slum slur sly smog smug snag snip snob snot snow snub snug soak soap soar sob
sobs sock soda sofa soft soil sold sole solo some son song sons soot sore sort soup sour sow sown soy spa
span spar spat sped spew spin spit spot spun spur spy stab stag star stem stew stir stub stud stun suck
sued suit sulk sum sums sumo sun sung sunk surf swan swap swat sway swim swum sync tab tabs tack taco tact
tad tag tags tail tale tall tame tan tang tank tap tape taps tar tart task taut tax taxi tea teal team
tear teas tech teen tend tens tent term test text thaw thee thin thou thug thus thy tick tide tidy tie
tied tier ties tile till tilt tin tint tiny tip tips tire toad toe toes toil toll tomb tome ton tone tons
tool toot tops tore torn toss tot tour tow town toy toys tram trap tray tree trek trim trio trip trod trot
tub tube tubs tuck tuft tug tuna tune turf tusk twig twin twit type undo upon ups urge urn used user uses
vain vamp vary vase vast vat veal veer veil vein vent vest vet veto vex via vial vibe vice vie view vile
vine visa volt vote vow vows wade wag wage wail wall wand wane ward ware warn wart wary wash wasp wave
wavy wax ways weak wear web webs wed weed week weep weld welp welt west wet whim whip whiz wick wig wild
wimp wing wink wins wipe wire wise wisp wit wits woe woes wok woke wolf womb woo wood woof wool wore worm
worn wove wrap wren wry wuss yak yam yank yap yard yawn yell yelp yen yoga yoke yolk yolo yore yuck zap
zeal zen zest zinc zip zone zoom
agh aagh argh urgh ptui grrr pfft psst tada waah whoo wheh
please really brother sister mother father master daddy mommy finally
`
