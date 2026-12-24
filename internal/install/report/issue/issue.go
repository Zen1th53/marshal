package issue

import (
	"net/url"
	"regexp"
)

var plain = regexp.MustCompile(`^[A-Za-z0-9._+/-]{1,40}$`)

// Address returns the page on which a new issue is written, with what Marshal
// knows already filled in. An issue is public, so nothing of the user's words or
// of the journal is in it. pages is the address of the repository; "" is
// returned when it is not one on the web.
func Address(pages, version, system, number string) string {
	u, err := url.Parse(pages)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return ""
	}
	fields := url.Values{}
	fields.Set("title", "Problem with Marshal "+known(version))
	fields.Set("body", "What happened:\n\n\n"+
		"Marshal: "+known(version)+"\n"+
		"System: "+known(system)+"\n"+
		"Report: "+known(number)+"\n\n"+
		"You can add the report file here. Read it first: everybody can see this page.\n")
	return u.JoinPath("issues", "new").String() + "?" + fields.Encode()
}

func known(value string) string {
	if !plain.MatchString(value) {
		return "not known"
	}
	return value
}
