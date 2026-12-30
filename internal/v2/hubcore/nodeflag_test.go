package hubcore

import "testing"

func TestNodeFlagByName(t *testing.T) {
	for _, c := range [][3]string{
		{"de4", "Italy 1", "🇮🇹"}, {"x", "ایتالیا", "🇮🇹"}, {"az-1", "Poland", "🇵🇱"}, {"us-1", "Canada", "🇨🇦"},
		{"ger5", "Netherlands 2", "🇳🇱"}, {"de1", "Germany 1", "🇩🇪"}, {"fi-1", "", "🇫🇮"}, {"zz", "Switzerland", "🇨🇭"},
	} {
		if got := nodeFlag(c[0], c[1]); got != c[2] {
			t.Errorf("%s %q: %s, want %s", c[0], c[1], got, c[2])
		}
	}
}
