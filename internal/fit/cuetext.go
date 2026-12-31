package fit

import (
	"strings"
	"unicode"

	"github.com/nobbs/domestique/internal/route"
)

// maxStreetRunes bounds a street name on a small screen. It also keeps the
// whole text, at four bytes a rune, inside the 255 bytes a FIT field holds.
const maxStreetRunes = 30

// cueText is what a device shows for a turn: the turn, and the street it leads
// onto where there is one. A U-turn stays on its street and names none.
func cueText(turn string, cue route.Cue) string {
	street := streetText(cue.Name)
	switch {
	case street == "" || cue.Turn == route.TurnUTurn:
		return turn
	case cue.Turn == route.TurnStraight:
		return turn + " " + street
	default:
		return turn + " onto " + street
	}
}

// streetText makes a map's name safe and short enough for a course file: a NUL
// would end the field early, and invalid UTF-8 or an over-long field is refused.
func streetText(name string) string {
	printable := strings.Map(func(char rune) rune {
		switch {
		case unicode.IsSpace(char):
			return ' '
		case char == unicode.ReplacementChar || !unicode.IsPrint(char):
			return -1
		default:
			return char
		}
	}, name)
	street := []rune(strings.Join(strings.Fields(printable), " "))
	if len(street) <= maxStreetRunes {
		return string(street)
	}

	return strings.TrimRight(string(street[:maxStreetRunes-3]), " ") + "..."
}
