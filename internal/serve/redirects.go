package serve

import (
	"strings"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/outdir"
)

// redirectIndex finds the redirect that applies to a request (6.6.6), among redirects whose froms are in the canonical
// form. It has them by the paths of their froms without a trailing "/" (content.TrimSlash), as Redirect.Matches
// compares paths.
type redirectIndex map[string]*redirectBucket

// redirectBucket is the redirects whose froms have the same path: those without a query, and the others by their first
// query parameter, which a request must have for them to match.
type redirectBucket struct {
	plain   []*outdir.ServerRedirect
	byParam map[string][]*outdir.ServerRedirect
}

func newRedirectIndex(rs []outdir.ServerRedirect) redirectIndex {
	x := make(redirectIndex)
	for i := range rs {
		r := &rs[i]
		path, query, _ := strings.Cut(r.From, "?")
		path = content.TrimSlash(path)
		b := x[path]
		if b == nil {
			b = &redirectBucket{byParam: make(map[string][]*outdir.ServerRedirect)}
			x[path] = b
		}
		if query == "" {
			b.plain = append(b.plain, r)
		} else {
			first, _, _ := strings.Cut(query, "&")
			b.byParam[first] = append(b.byParam[first], r)
		}
	}
	return x
}

// match returns the redirect that applies to target, the path of a request from the site URL with its query, if any;
// nil if none does. Of the redirects that match target, the one with the most query parameters applies, and of as many,
// the one with the smallest from.
func (x redirectIndex) match(target string) *outdir.ServerRedirect {
	t, _, _ := strings.Cut(target, "#")
	path, query, _ := strings.Cut(content.CanonicalFrom(t), "?")
	b := x[content.TrimSlash(path)]
	if b == nil {
		return nil
	}
	var best *outdir.ServerRedirect
	consider := func(rs []*outdir.ServerRedirect) {
		for _, r := range rs {
			if (content.Redirect{From: r.From}).Matches(target) &&
				(best == nil || content.ComparePrecedence(r.From, best.From) < 0) {
				best = r
			}
		}
	}
	consider(b.plain)
	if query != "" {
		for p := range strings.SplitSeq(query, "&") {
			consider(b.byParam[p])
		}
	}
	return best
}
