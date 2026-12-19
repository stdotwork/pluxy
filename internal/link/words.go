package link

import (
	"crypto/rand"
	"math/big"
	"slices"
	"strings"
)

var matchWords = strings.Fields(`
acorn amber anchor apple arrow aspen badge bagel bamboo banjo basil beacon berry birch bison blossom
bramble breeze brook cabin cactus camel candle canyon cedar cherry cider cinder clover cobalt comet coral
cotton crane crystal daisy delta dune eagle ember falcon fern fiddle finch fjord flint forest fossil
garnet gecko ginger glacier granite harbor hazel heron honey indigo iris island ivory jasper juniper
kettle kiwi lagoon lantern lemon lilac lotus maple marble meadow mango mint moss nectar nickel nutmeg
oasis ocean olive onyx orchid otter oyster panda pebble pepper pine plum pollen poppy prairie quartz
quill rabbit raven reef ripple river robin saffron sage salmon sapphire shell sierra silver sparrow
spruce summit sunset thistle thunder tiger topaz tulip tundra velvet violet walnut willow
`)

func validMatch(s string) bool {
	parts := strings.Split(s, "-")
	return len(parts) == 3 && slices.Contains(matchWords, parts[0]) && slices.Contains(matchWords, parts[1]) && slices.Contains(matchWords, parts[2])
}

func matchPhrase() string {
	var words []string
	for len(words) < 3 {
		n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(matchWords))))
		if w := matchWords[n.Int64()]; !slices.Contains(words, w) {
			words = append(words, w)
		}
	}
	return strings.Join(words, "-")
}
