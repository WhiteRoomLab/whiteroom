// Package outdir has the parts of the form of the output directory that the build writes and the built-in server reads
// (4.3, 9.5): the names, the names of the releases and server.json. It is apart from the build because the tests of the
// build use the server.
package outdir

import "strings"

// A release is releases/<name>, which has public/ and server.json; current is the symbolic link, relative, to the
// release that is published, releases/<name>.
const (
	ReleasesDir = "releases"
	CurrentLink = "current"
	PublicDir   = "public"
	ServerFile  = "server.json"
)

// IsReleaseName reports whether name is 16 lower case hex digits, as the name of a release that the build makes.
func IsReleaseName(name string) bool {
	return len(name) == 16 && strings.Trim(name, "0123456789abcdef") == ""
}

// ReleaseOf returns the name of the release that target, the target of current, points to if it is releases/<name>
// with a release name (IsReleaseName).
func ReleaseOf(target string) (name string, ok bool) {
	if name, ok := strings.CutPrefix(target, ReleasesDir+"/"); ok && IsReleaseName(name) {
		return name, true
	}
	return "", false
}

// ServerList is server.json, what the built-in server needs to serve the public directory of a release (6.6.6).
type ServerList struct {
	Base      string           `json:"base"` // the path of the site URL in the canonical form of froms; "" at the root
	Redirects []ServerRedirect `json:"redirects"`
	NotFound  []NotFoundPage   `json:"notFound"`
	Index     []string         `json:"index"`
}

// ServerRedirect is a redirect in server.json.
type ServerRedirect struct {
	From   string `json:"from"`
	To     string `json:"to"` // the Location of the responses
	Status int    `json:"status"`
}

// NotFoundPage is the 404 page of the paths that start with Prefix, a path from the site URL that ends with "/".
type NotFoundPage struct {
	Prefix string `json:"prefix"`
	Page   string `json:"page"` // its path from the site URL
}
