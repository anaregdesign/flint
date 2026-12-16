package httpserver

import (
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/anaregdesign/flint/server/internal/identity"
)

// Parse supported basic ranges independently. One malformed preference
// must not discard unrelated preferences or turn q=0 into an opt-in.
var preference = regexp.MustCompile(`(?i)^([a-z]{1,8})(?:-[a-z0-9]{1,8})*(?:[ \t]*;[ \t]*q=(0(?:\.[0-9]{0,3})?|1(?:\.0{0,3})?))?$`)

func language(r *http.Request) string {
	choices := r.CookiesNamed("flint-language")
	if len(choices) == 1 && identity.SupportedLanguage(choices[0].Value) {
		return choices[0].Value
	}
	selected, best := "en", 0
	for _, header := range r.Header.Values("Accept-Language") {
		for part := range strings.SplitSeq(header, ",") {
			match := preference.FindStringSubmatch(strings.Trim(part, " \t"))
			if match == nil || !identity.SupportedLanguage(strings.ToLower(match[1])) {
				continue
			}
			quality := 1000
			if q := match[2]; q != "" && q[0] == '0' {
				_, fraction, _ := strings.Cut(q, ".")
				quality, _ = strconv.Atoi((fraction + "000")[:3])
			}
			if quality > best {
				selected, best = strings.ToLower(match[1]), quality
			}
		}
	}
	return selected
}
