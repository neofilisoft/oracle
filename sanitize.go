package oracle

import "strings"

var outputFilter = strings.NewReplacer(
	"\u2014", "-",
	"\u2013", "-",
	"\u2015", "-",
	"\u2212", "-",
	"*", "",
	"`", "",
)

// Sanitize makes model output safe for the plain text renderer Oracle targets:
// no long dashes, no bold or code markers. It maps one character to one
// replacement, so it is safe to apply to each streamed fragment on its own.
func Sanitize(s string) string { return outputFilter.Replace(s) }
