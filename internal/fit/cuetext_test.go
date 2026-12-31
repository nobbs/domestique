package fit

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nobbs/domestique/internal/route"
)

func TestCoursePointsNameTheStreetATurnLeadsOnto(t *testing.T) {
	stage := testStage(t)
	tests := map[string]struct {
		want string
		cue  route.Cue
	}{
		"a turn":            {"Left onto Kaiserstraße", route.Cue{Turn: route.TurnLeft, Name: "Kaiserstraße"}},
		"a roundabout":      {"Roundabout exit 2 onto B 3", route.Cue{Turn: route.TurnRoundabout, Exit: 2, Name: "B 3"}},
		"straight on":       {"Straight on Kaiserstraße", route.Cue{Turn: route.TurnStraight, Name: "Kaiserstraße"}},
		"a U-turn":          {"U-turn", route.Cue{Turn: route.TurnUTurn, Name: "Kaiserstraße"}},
		"no name":           {"Left", route.Cue{Turn: route.TurnLeft}},
		"nothing printable": {"Left", route.Cue{Turn: route.TurnLeft, Name: "\x00\u202e \n"}},
		"control characters": {
			"Left onto Am Alten Markt", route.Cue{Turn: route.TurnLeft, Name: " Am\x00 Alten\n\t\xffMarkt\u200b "},
		},
		"exactly the limit": {
			"Left onto " + strings.Repeat("ß", 30), route.Cue{Turn: route.TurnLeft, Name: strings.Repeat("ß", 30)},
		},
		"over the limit": {
			"Left onto Straße der Deutsch-Französi...",
			route.Cue{Turn: route.TurnLeft, Name: "Straße der Deutsch-Französischen Freundschaft"},
		},
		"far over the limit": {
			"Roundabout exit 2 onto " + strings.Repeat("𝕊", 27) + "...",
			route.Cue{Turn: route.TurnRoundabout, Exit: 2, Name: strings.Repeat("𝕊", 5000)},
		},
	}
	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			course := decodeCourse(t, mustEncode(t, &stage, []route.Cue{test.cue}))

			require.Len(t, course.CoursePoints, 1, "course points")
			assert.Equal(t, test.want, course.CoursePoints[0].Name)
		})
	}
}
