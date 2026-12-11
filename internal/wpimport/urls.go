package wpimport

import (
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/phpserialize"
	"github.com/WhiteRoomLab/whiteroom/internal/wxr"
)

// urlIndex finds the post of WordPress that a URL of the old site is the address of: a page, an entry, an attachment
// page, or an attachment file. The attachments that are not imported (importsAttachment) are not in it.
type urlIndex struct {
	home  *url.URL
	base  string           // the path of the home, in the form of content.CanonicalFrom, without a slash at its end
	paths map[string]int64 // the path in the site, in the form of content.CanonicalFrom and with no run of slashes -> the ID of the post
	files map[string]int64 // the paths in paths that are those of files of attachments, not of their pages -> the ID of the attachment
}

// urlIndex returns the index of the URLs of the WXR, which it makes when it is first needed.
func (x *wxrIndex) urlIndex() *urlIndex {
	if x.urls == nil {
		x.urls = newURLIndex(x.e)
	}
	return x.urls
}

// oldHome is the home of the old site: the link of the channel, else wp:base_blog_url (Seed has the other order on
// purpose).
func oldHome(e *wxr.Export) *url.URL {
	if h := parseHome(e.Channel.Link); h != nil {
		return h
	}
	return parseHome(e.Channel.BaseBlogURL)
}

func newURLIndex(e *wxr.Export) *urlIndex {
	x := &urlIndex{paths: make(map[string]int64), files: make(map[string]int64)}
	if e == nil {
		return x
	}
	x.home = oldHome(e)
	if x.home == nil {
		return x
	}
	x.base = homeBase(x.home)
	for i := range e.Items {
		it := &e.Items[i]
		// Its paths would hold back those of an attachment that is imported, as the first in the WXR has a path.
		if it.Type == "attachment" && !importsAttachment(it) {
			continue
		}
		if p, ok := linkPath(x.home, it.Link); ok {
			x.add(p, it.ID)
		}
		if it.Type == "attachment" {
			x.addFiles(it)
		}
	}
	return x
}

// MediaURL is a file of the old site that is the address of a medium.
type MediaURL struct {
	// Path is the path after the home page of the old site, in the form of content.CanonicalFrom, as the WXR writes it: the
	// file name is not made NFC.
	Path string
	// Post is the wp:post_id of the attachment.
	Post int64
	// Media is the ID of the medium.
	Media string
}

// MediaURLs returns, by their paths, the files of the old site that are the addresses of the media that were imported: the
// file that wp:attachment_url gives, and those that _wp_attachment_metadata names (the smaller sizes, the previews of a
// PDF, and the original image of a scaled one), which all give the medium of their attachment. A path that two attachments
// have is that of the first in the WXR, as in the links of a body. The pages of the attachments (their links) are not
// here, and the redirects are for the caller to make. Call it after Media, which takes out the attachments that it did not
// import. The attachments in the trash and the automatic drafts do not count: a path that one of them has too is that of
// the first of the others that has it.
func (imp *Import) MediaURLs() []MediaURL {
	var urls []MediaURL
	for p, post := range imp.index().urlIndex().files {
		kind, id, ok := imp.IDs.Lookup(Object{Kind: ObjectPost, ID: post})
		if !ok || kind != content.RefMedia {
			continue
		}
		if _, ok := imp.Ref(content.RefMedia, id); !ok {
			continue
		}
		urls = append(urls, MediaURL{Path: p, Post: post, Media: id})
	}
	slices.SortFunc(urls, func(a, b MediaURL) int { return strings.Compare(a.Path, b.Path) })
	return urls
}

// add records that the path is the address of the post id, unless an earlier post has it. The path is kept as lookup reads an
// address, with each run of slashes made one.
func (x *urlIndex) add(p string, id int64) {
	p = collapseSlashes(p)
	if _, ok := x.paths[p]; !ok {
		x.paths[p] = id
	}
}

// addFile is add for a file of the attachment id, which is also kept in files if the path is then the address of id.
func (x *urlIndex) addFile(p string, id int64) {
	x.add(p, id)
	p = collapseSlashes(p)
	if x.paths[p] == id {
		x.files[p] = id
	}
}

// rawPath writes the path p, which is not escaped, in the form of the paths of the index.
func rawPath(p string) string {
	return content.CanonicalFrom((&url.URL{Path: p}).EscapedPath())
}

// addFiles records the files of the attachment it: the one that wp:attachment_url has, and the others that are next to
// it, by the names that the metadata gives: the smaller sizes, and the original image of a scaled one.
func (x *urlIndex) addFiles(it *wxr.Item) {
	main, ok := linkPath(x.home, it.AttachmentURL)
	if !ok {
		return
	}
	x.addFile(main, it.ID)
	attached, _ := it.Meta.Get("_wp_attached_file")
	attached = strings.TrimLeft(strings.TrimSpace(attached), "/")
	if attached == "" || strings.ContainsAny(attached, "?#") {
		return
	}
	// The files are in the directory of the attached file, in the place of the uploads that the address tells.
	uploads, ok := strings.CutSuffix(main, rawPath("/"+attached))
	if !ok {
		return
	}
	dir := path.Dir("/" + attached)
	for _, name := range x.fileNames(it) {
		if name != "" && name != "." && name != ".." && !strings.ContainsAny(name, "/?#") {
			x.addFile(uploads+rawPath(path.Join(dir, name)), it.ID)
		}
	}
}

// fileNames returns the names of the files that the metadata of the attachment gives, or none if it cannot be read.
func (x *urlIndex) fileNames(it *wxr.Item) []string {
	value, ok := it.Meta.Get("_wp_attachment_metadata")
	if !ok {
		return nil
	}
	v, err := Unserialize(nil, Source{}, wxr.Meta{Key: "_wp_attachment_metadata", Value: value})
	if err != nil {
		return nil
	}
	var names []string
	if sizes, ok := v.Lookup("sizes"); ok && sizes.Kind == phpserialize.Array {
		for _, e := range sizes.Array {
			if f, ok := e.Value.Lookup("file"); ok && f.Kind == phpserialize.String {
				names = append(names, f.Str)
			}
		}
	}
	if o, ok := v.Lookup("original_image"); ok && o.Kind == phpserialize.String {
		names = append(names, o.Str)
	}
	return names
}

// lookup tells whether u, an absolute URL, is an address in the site of the WXR: its scheme is http or https, and its
// host and port are those of the home, and its path is under the home's. sitePath is then the path after that of the
// home, in the form of content.CanonicalFrom, with each run of slashes made one, such as "/about/", and id is the post
// that it is the address of in WordPress, or 0 if it is not that of one. The home with a query is the address of a post
// only if the query names it (p, page_id, attachment_id); the other queries, such as ?cat=3 and ?s=tea, are lists that
// WordPress makes, not the front page.
func (x *urlIndex) lookup(u *url.URL) (id int64, sitePath string, same bool) {
	if x.home == nil {
		return 0, "", false
	}
	sitePath, ok := sitePathOf(x.home, x.base, u)
	if !ok {
		return 0, "", false
	}
	sitePath = collapseSlashes(sitePath)
	if (sitePath == "/" || sitePath == "/index.php") && u.RawQuery != "" {
		return plainID(u.RawQuery), sitePath, true
	}
	id = x.paths[sitePath]
	if id == 0 && sitePath != "/" {
		if alt, ok := strings.CutSuffix(sitePath, "/"); ok {
			id = x.paths[alt]
		} else {
			id = x.paths[sitePath+"/"]
		}
	}
	return id, sitePath, true
}

// linkDest is where an address in the HTML of the old site goes (6.10.5, "Links").
type linkDest struct {
	// kind is content.RefEntry or content.RefMedia if the address is that of a page or a file that was imported, and "" if
	// it is not.
	kind     content.RefKind
	id       string // of the entry or the medium
	href     string // the address that the link keeps if kind is "", and else the path of the address in the old site
	fragment string // of the address, unescaped, with an entry
}

// linkDest finds where abs goes, the address that ref, which is href parsed, has in the HTML, resolved against its base: an
// entry or a medium that was imported, else the path in the site if it is an address of the old site, else the address as it
// is. Whether the address is acceptable as a link is for the caller to check.
func (e bodyEnv) linkDest(href string, ref, abs *url.URL) linkDest {
	id, sitePath, same := e.idx.urlIndex().lookup(abs)
	if !same {
		made := href
		if ref.Scheme == "" {
			made = abs.String()
		}
		return linkDest{href: made}
	}
	// A page of the old site that is not imported, or one that is not a post, such as the list of a term, keeps its path.
	h := sitePath
	if abs.RawQuery != "" {
		h += "?" + abs.RawQuery
	}
	if f := abs.EscapedFragment(); f != "" {
		h += "#" + f
	}
	if id >= 1 {
		if kind, to, _, ok := e.postRef(id); ok && (kind == content.RefEntry || kind == content.RefMedia) {
			return linkDest{kind: kind, id: to, href: h, fragment: abs.Fragment}
		}
	}
	return linkDest{href: h}
}

// collapseSlashes makes each run of slashes in p one, as the servers read a path.
func collapseSlashes(p string) string {
	if !strings.Contains(p, "//") {
		return p
	}
	var b strings.Builder
	for i := range len(p) {
		if p[i] != '/' || i == 0 || p[i-1] != '/' {
			b.WriteByte(p[i])
		}
	}
	return b.String()
}

// plainID returns the number in the first of p, page_id and attachment_id in the query that is a number of 1 or more
// and the first of them that is written, or 0.
func plainID(query string) int64 {
	for pair := range strings.SplitSeq(query, "&") {
		key, value, _ := strings.Cut(pair, "=")
		if k, err := url.QueryUnescape(key); err != nil || (k != "p" && k != "page_id" && k != "attachment_id") {
			continue
		}
		v, err := url.QueryUnescape(value)
		if err != nil || !isDigits(v) {
			return 0
		}
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return 0
		}
		return id
	}
	return 0
}
