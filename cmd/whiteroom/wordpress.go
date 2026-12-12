package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/WhiteRoomLab/whiteroom/internal/build"
	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/fspath"
	"github.com/WhiteRoomLab/whiteroom/internal/wpimport"
	"github.com/WhiteRoomLab/whiteroom/internal/wprest"
)

const wordpressUsage = `Usage:
  whiteroom wordpress propose [flags] WXR WORK
        guess the settings of an import of the WordPress export WXR into the new
        work directory WORK, to be corrected
  whiteroom wordpress import [flags] WXR WORK SITE
        import WXR with the corrected settings in WORK into the new site
        directory SITE

The two steps are meant to be run in this order: propose writes the settings and
the report into WORK; the person who imports corrects the settings, and import
writes the site directory SITE, which whiteroom build can then build, and whiteroom
init can import into a store. Neither command connects to a daemon or reads a
config file.

Run "whiteroom wordpress propose -h" or "whiteroom wordpress import -h" for the
flags.
`

const wordpressProposeUsage = `Usage: whiteroom wordpress propose [flags] WXR WORK

Read the WordPress export WXR, and the schema file and the REST API of the site if
they are given, and guess the settings of an import. WORK is a directory that is
missing, with its parent in place, or empty. The command writes into it:

  settings.json  the proposed settings, which are to be corrected
  schema.yaml    the schema file of -schema, if it is given
  rest.json      the REST API of the site, if -rest, -rest-api or -snapshot is given
  propose.txt    the report, a line for each note: what the import cannot read
  propose.json   the same report, as JSON

A note is "skipped" (not imported), "changed" (imported, but changed) or "review"
(to be checked). Notes are normal and do not make the command fail. If the command
fails, it removes the files that it wrote into WORK, and WORK if it made it; it
never replaces or removes a file that is in WORK already.

With -rest or -rest-api, the command reads the public REST API of the site at the
address that WXR gives for it, which it sends only GET requests to. With -snapshot,
it reads a file that an earlier run wrote as rest.json, instead of the site.

Exit codes: 0 on success, 1 on failure, 2 on a usage error.

Flags:
`

const wordpressImportUsage = `Usage: whiteroom wordpress import [flags] WXR WORK SITE

Import the WordPress export WXR into the new site directory SITE, with the settings
in WORK/settings.json, which whiteroom wordpress propose wrote and the person who
imports corrected, and with WORK/schema.yaml and WORK/rest.json if they are there.
WORK is the directory of that run, with the same WXR. SITE is a directory that is
missing, with its parent in place, or empty, and is not WORK.

The media are read from a copy of wp-content/uploads of the old site (-uploads),
or downloaded from the old site, from the address that WXR gives for it (-download),
or both: what the copy does not have is downloaded. The theme is that of -theme,
which is not copied into SITE.

The command writes the documents of the site and the originals of the media into
SITE, and the report into WORK, as import.txt and import.json, which replace those
of an earlier run. The entries and the media are created by an account ID
that belongs to no account. Then it checks SITE with the theme as whiteroom build
does before it writes a release, which does not read the originals.

The notes of the report are to be reviewed; they are normal, and do not make the
command fail. Before it writes SITE, the command removes the report of an earlier
run from WORK. If the import fails or is interrupted while it writes SITE, it
removes what it wrote into SITE (and SITE, if it made it), and no report is left
in WORK. If the check finds problems, or is interrupted, the command prints them
and keeps SITE and the report: correct the settings and import again into a new
directory, or correct the files of SITE.

Exit codes: 0 on success, 1 on failure, 2 on a usage error.

Flags:
`

// runWordPress runs whiteroom wordpress with args, those after wordpress.
func runWordPress(ctx context.Context, args []string, e env) int {
	if len(args) == 0 {
		printf(e.stderr, "%s", wordpressUsage)
		return 2
	}
	switch args[0] {
	case "propose":
		return wordpressPropose(ctx, args[1:], e)
	case "import":
		return wordpressImport(ctx, args[1:], e)
	case "help", "-h", "-help", "--help":
		printf(e.stdout, "%s", wordpressUsage)
		return 0
	}
	printf(e.stderr, "whiteroom wordpress: unknown subcommand %q\nRun \"whiteroom help\" for usage.\n", args[0])
	return 2
}

// newWordPressFlags returns the flags of the command name, which print the usage on stderr.
func newWordPressFlags(name, usage string, stderr io.Writer) *flag.FlagSet {
	flags := flag.NewFlagSet(name, flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		printf(flags.Output(), "%s", usage)
		flags.PrintDefaults()
	}
	return flags
}

// hostList is a flag that can be given more than once.
type hostList []string

func (h *hostList) String() string { return strings.Join(*h, ",") }

func (h *hostList) Set(v string) error {
	*h = append(*h, v)
	return nil
}

// checkOutDir checks that path is a directory that is empty, or is missing and has a directory as its parent, and
// reports whether it exists. It writes nothing.
func checkOutDir(path string) (exists bool, err error) {
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		parent := filepath.Dir(filepath.Clean(path))
		pi, err := os.Stat(parent)
		if err != nil {
			return false, err
		}
		if !pi.IsDir() {
			return false, fmt.Errorf("%s is not a directory", parent)
		}
		return false, nil
	case err != nil:
		return false, err
	case !info.IsDir():
		return true, fmt.Errorf("%s is not a directory", path)
	}
	names, err := os.ReadDir(path)
	if err != nil {
		return true, err
	}
	if len(names) > 0 {
		return true, fmt.Errorf("%s is not empty", path)
	}
	return true, nil
}

// makeOutDir makes the directory path, which checkOutDir found to be missing unless exists is true, and reports whether
// it did.
func makeOutDir(path string, exists bool) (created bool, err error) {
	if exists {
		return false, nil
	}
	if err := os.Mkdir(path, 0o755); err != nil {
		return false, err
	}
	return true, nil
}

// outFile is a file that a command writes into a directory.
type outFile struct {
	name string
	data []byte
}

// writeFiles writes the files into dir, none of which may be there already, and returns the names of those that it
// created, also on an error.
func writeFiles(dir string, files []outFile) (written []string, err error) {
	for _, f := range files {
		file, err := os.OpenFile(filepath.Join(dir, f.name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return written, err
		}
		written = append(written, f.name)
		_, err = file.Write(f.data)
		if cerr := file.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return written, err
		}
	}
	return written, nil
}

// removeFiles removes the files called names from dir, and nothing else.
func removeFiles(dir string, names []string) {
	for _, name := range names {
		_ = os.Remove(filepath.Join(dir, name))
	}
}

// printInputError prints err, an error of reading the file path: the problems that name the file name, or none, with
// the path, and any other error after the name of the command.
func printInputError(ctx context.Context, w io.Writer, command, path, name string, err error) {
	var es content.Errors
	var ce *content.Error
	switch {
	case errors.As(err, &es):
		for _, e := range es {
			printf(w, "%s\n", relocate(e, path, name).Error())
		}
	case errors.As(err, &ce):
		printf(w, "%s\n", relocate(ce, path, name).Error())
	case ctx.Err() != nil && errors.Is(err, ctx.Err()):
		printf(w, "%s: interrupted\n", command)
	default:
		printf(w, "%s: %v\n", command, err)
	}
}

func relocate(e *content.Error, path, name string) *content.Error {
	c := *e
	if c.File == "" || c.File == name {
		c.File = path
	}
	return &c
}

// workLocator prints the problems of the import that have no file, which are about the settings or the schema file in
// WORK, with the file and the position of the problem in it.
type workLocator struct {
	settings   content.SiteFile
	schemaFile string
	hasSchema  bool
	schema     []byte
}

// file returns the file in WORK that the problem at the JSON Pointer path is about: the settings if its first key is one
// of the settings, and else the schema file, if WORK has one.
func (l workLocator) file(path string) content.SiteFile {
	key, _, _ := strings.Cut(strings.TrimPrefix(path, "/"), "/")
	if l.hasSchema && !slices.Contains(wpimport.SettingsKeys(), key) {
		return content.SiteFile{Name: l.schemaFile, Data: l.schema}
	}
	return l.settings
}

// printError prints err as p.printError does, but locates the problems that have no file.
func (l workLocator) printError(ctx context.Context, p errorPrinter, err error) {
	if join, ok := err.(interface{ Unwrap() []error }); ok {
		for _, e := range join.Unwrap() {
			l.printError(ctx, p, e)
		}
		return
	}
	var es content.Errors
	var ce *content.Error
	switch {
	case errors.As(err, &es):
		for _, e := range es {
			l.printProblem(p, e)
		}
	case errors.As(err, &ce):
		l.printProblem(p, ce)
	default:
		p.printError(ctx, err)
	}
}

func (l workLocator) printProblem(p errorPrinter, e *content.Error) {
	if e.File != "" {
		p.printProblem(e)
		return
	}
	for _, located := range content.LocateErrors(e, l.file(e.Path)) {
		printf(p.w, "%s\n", located.Error())
	}
}

// noteSummary returns the counts of the notes of rep by kind.
func noteSummary(rep *wpimport.Report) string {
	var review, changed, skipped int
	for _, n := range rep.Notes() {
		switch n.Kind {
		case wpimport.Review:
			review++
		case wpimport.Changed:
			changed++
		case wpimport.Skipped:
			skipped++
		}
	}
	return count(review, "review note") + ", " + count(changed, "changed note") + ", " + count(skipped, "skipped note")
}

// reportNames returns the names of the files of the report called name.
func reportNames(name string) []string { return []string{name + ".txt", name + ".json"} }

// reportFiles returns the files of the report rep, called name.txt and name.json.
func reportFiles(rep *wpimport.Report, name string) ([]outFile, error) {
	var txt, js bytes.Buffer
	if err := rep.WriteText(&txt); err != nil {
		return nil, err
	}
	if err := rep.WriteJSON(&js); err != nil {
		return nil, err
	}
	return []outFile{{name + ".txt", txt.Bytes()}, {name + ".json", js.Bytes()}}, nil
}

// readWXR reads the WXR in the file path, which the report and the errors call by the name of the file.
func readWXR(ctx context.Context, path string) (*wpimport.Import, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	name := filepath.Base(path)
	exp, rep, err := wpimport.Read(ctx, name, f)
	if err != nil {
		return nil, err
	}
	return wpimport.New(name, exp, rep), nil
}

// readSchema reads the schema file path, which is optional if optional is true: then a file that is missing gives nil.
func readSchema(path string, optional bool) (defs *content.Site, data []byte, err error) {
	data, err = os.ReadFile(path)
	if err != nil {
		if optional && errors.Is(err, fs.ErrNotExist) {
			return nil, nil, nil
		}
		return nil, nil, err
	}
	defs = new(content.Site)
	if err := defs.UnmarshalSchema(data); err != nil {
		return nil, nil, err
	}
	return defs, data, nil
}

// readSnapshot reads the snapshot of the REST API in the file path, which is optional if optional is true: then a file
// that is missing gives nil.
func readSnapshot(path string, optional bool) (*wprest.Snapshot, error) {
	f, err := os.Open(path)
	if err != nil {
		if optional && errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	defer func() { _ = f.Close() }()
	snap, err := wprest.ReadSnapshot(f, wprest.Options{})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return snap, nil
}

// wordpressPropose runs whiteroom wordpress propose with args, those after propose.
func wordpressPropose(ctx context.Context, args []string, e env) int {
	flags := newWordPressFlags("whiteroom wordpress propose", wordpressProposeUsage, e.stderr)
	var schemaFile, snapshotFile, restAPI string
	var rest bool
	flags.StringVar(&schemaFile, "schema", "", "read the schema file `FILE` (site/schema.yaml of the developer of the new site), "+
		"and copy it into WORK")
	flags.BoolVar(&rest, "rest", false, "read the REST API of the old site, from the address that WXR gives for it")
	flags.StringVar(&restAPI, "rest-api", "", "read the REST API at the root `URL`, such as https://example.com/wp-json/; implies -rest")
	flags.StringVar(&snapshotFile, "snapshot", "", "read the REST API from the snapshot `FILE` that an earlier run wrote as rest.json")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 2 {
		return usageError(flags, "give the WXR and the work directory WORK, and nothing else, after the flags")
	}
	if (rest || restAPI != "") && snapshotFile != "" {
		return usageError(flags, "-snapshot cannot be given with -rest or -rest-api")
	}
	rest = rest || restAPI != ""
	wxrFile, work := flags.Arg(0), flags.Arg(1)
	command := flags.Name()
	fail := func(err error) int {
		printf(e.stderr, "%s: %v\n", command, err)
		return 1
	}

	exists, err := checkOutDir(work)
	if err != nil {
		return fail(err)
	}
	var defs *content.Site
	var schema []byte
	if schemaFile != "" {
		if defs, schema, err = readSchema(schemaFile, false); err != nil {
			printInputError(ctx, e.stderr, command, schemaFile, "", err)
			return 1
		}
	}
	var snap *wprest.Snapshot
	if snapshotFile != "" {
		if snap, err = readSnapshot(snapshotFile, false); err != nil {
			return fail(err)
		}
	}
	imp, err := readWXR(ctx, wxrFile)
	if err != nil {
		printInputError(ctx, e.stderr, command, wxrFile, filepath.Base(wxrFile), err)
		return 1
	}
	switch {
	case snap != nil:
		imp.REST, imp.RESTFile = snap, filepath.Base(snapshotFile)
	case rest:
		home := imp.WXR.Channel.Link
		if home == "" {
			return fail(errors.New("the WXR gives no address of the site to read the REST API of: give -rest-api, or -snapshot"))
		}
		if imp.REST, err = wprest.Fetch(ctx, home, wprest.Options{API: restAPI}); err != nil {
			printInputError(ctx, e.stderr, command, home, "", err)
			return 1
		}
		imp.RESTFile = imp.REST.API
	}

	created, err := makeOutDir(work, exists)
	if err != nil {
		return fail(err)
	}
	// os.Remove, not RemoveAll: a directory that something else wrote into stays.
	undo := func(written []string) {
		removeFiles(work, written)
		if created {
			_ = os.Remove(work)
		}
	}
	files, err := proposeFiles(imp, defs, schema)
	if err != nil {
		undo(nil)
		printInputError(ctx, e.stderr, command, "", "", err)
		return 1
	}
	if written, err := writeFiles(work, files); err != nil {
		undo(written)
		return fail(err)
	}
	printf(e.stdout, "wrote the proposed settings to %s: correct them, then run whiteroom wordpress import\n",
		fspath.Join(work, "settings.json"))
	printf(e.stdout, "report: %s, in %s\n", noteSummary(imp.Report), fspath.Join(work, "propose.txt"))
	return 0
}

// proposeFiles proposes the settings of imp, with the schema file defs that has the bytes schema (nil if there is none),
// and returns the files of WORK.
func proposeFiles(imp *wpimport.Import, defs *content.Site, schema []byte) ([]outFile, error) {
	settings, err := imp.ProposeSettings(defs)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := settings.WriteJSON(&buf); err != nil {
		return nil, err
	}
	files := []outFile{{"settings.json", buf.Bytes()}}
	if schema != nil {
		files = append(files, outFile{"schema.yaml", schema})
	}
	if imp.REST != nil {
		var snap bytes.Buffer
		if err := imp.REST.WriteJSON(&snap); err != nil {
			return nil, err
		}
		files = append(files, outFile{"rest.json", snap.Bytes()})
	}
	report, err := reportFiles(imp.Report, "propose")
	if err != nil {
		return nil, err
	}
	return append(files, report...), nil
}

// wordpressImport runs whiteroom wordpress import with args, those after import.
func wordpressImport(ctx context.Context, args []string, e env) int {
	flags := newWordPressFlags("whiteroom wordpress import", wordpressImportUsage, e.stderr)
	var theme, uploads string
	var download bool
	var hosts hostList
	flags.StringVar(&theme, "theme", "", "check the site with the theme in the directory `DIR` (needed)")
	flags.StringVar(&uploads, "uploads", "", "read the media from the copy of wp-content/uploads of the old site in the directory `DIR`")
	flags.BoolVar(&download, "download", false, "download the media that the copy does not have from the old site")
	flags.Var(&hosts, "download-host", "download from the host `HOST` too, such as that of a CDN; can be given more than once; needs -download")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	switch {
	case flags.NArg() != 3:
		return usageError(flags, "give the WXR, the work directory WORK and the new site directory SITE, and nothing else, "+
			"after the flags")
	case theme == "":
		return usageError(flags, "no theme: give -theme")
	case uploads == "" && !download:
		return usageError(flags, "no source of the media: give -uploads or -download")
	case len(hosts) > 0 && !download:
		return usageError(flags, "-download-host needs -download")
	}
	wxrFile, work, site := flags.Arg(0), flags.Arg(1), flags.Arg(2)
	command := flags.Name()
	fail := func(err error) int {
		printf(e.stderr, "%s: %v\n", command, err)
		return 1
	}

	workInfo, err := os.Stat(work)
	switch {
	case err != nil:
		return fail(err)
	case !workInfo.IsDir():
		return fail(fmt.Errorf("%s is not a directory", work))
	}
	if siteInfo, err := os.Stat(site); err == nil && os.SameFile(workInfo, siteInfo) {
		return fail(fmt.Errorf("%s is the work directory %s: give a new directory as SITE", site, work))
	}
	exists, err := checkOutDir(site)
	if err != nil {
		return fail(err)
	}
	themeInfo, err := os.Stat(theme)
	switch {
	case err != nil:
		return fail(err)
	case !themeInfo.IsDir():
		return fail(fmt.Errorf("%s is not a directory", theme))
	}

	settingsFile := fspath.Join(work, "settings.json")
	data, err := os.ReadFile(settingsFile)
	if err != nil {
		return fail(err)
	}
	settings, err := wpimport.ReadSettings(settingsFile, data)
	if err != nil {
		printInputError(ctx, e.stderr, command, settingsFile, settingsFile, err)
		return 1
	}
	schemaFile := fspath.Join(work, "schema.yaml")
	defs, schemaData, err := readSchema(schemaFile, true)
	if err != nil {
		printInputError(ctx, e.stderr, command, schemaFile, "", err)
		return 1
	}
	snap, err := readSnapshot(fspath.Join(work, "rest.json"), true)
	if err != nil {
		return fail(err)
	}
	imp, err := readWXR(ctx, wxrFile)
	if err != nil {
		printInputError(ctx, e.stderr, command, wxrFile, filepath.Base(wxrFile), err)
		return 1
	}
	if snap != nil {
		imp.REST, imp.RESTFile = snap, "rest.json"
	}
	opts := wpimport.RunOptions{Settings: settings, Defs: defs, By: imp.AccountID()}
	if uploads != "" {
		root, err := os.OpenRoot(uploads)
		if err != nil {
			return fail(err)
		}
		defer func() { _ = root.Close() }()
		opts.Media.Uploads = root.FS()
	}
	if download {
		opts.Media.Download = &wpimport.Downloader{Hosts: hosts}
	}

	p := errorPrinter{w: e.stderr, command: command, site: site, theme: theme}
	loc := workLocator{settings: content.SiteFile{Name: settingsFile, Data: data}, schemaFile: schemaFile, hasSchema: defs != nil,
		schema: schemaData}
	for _, name := range reportNames("import") {
		if err := os.Remove(filepath.Join(work, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fail(err)
		}
	}
	created, err := makeOutDir(site, exists)
	if err != nil {
		return fail(err)
	}
	if err := imp.WriteSite(ctx, site, opts); err != nil {
		if created {
			_ = os.Remove(site)
		}
		loc.printError(ctx, p, err)
		return 1
	}
	files, err := reportFiles(imp.Report, "import")
	if err == nil {
		var written []string
		if written, err = writeFiles(work, files); err != nil {
			removeFiles(work, written)
		}
	}
	if err != nil {
		return fail(fmt.Errorf("%w (the site in %s is written)", err, site))
	}

	src, closeSite, err := openSite(site, theme)
	if err == nil {
		defer closeSite()
		err = build.Check(ctx, src, "")
	}
	if err != nil {
		p.printError(ctx, err)
		if ctx.Err() == nil {
			printf(e.stderr, "%s: the site in %s does not pass the checks of the build; correct the settings and import again "+
				"into a new directory, or correct the files of the site\n", command, site)
		}
		return 1
	}
	printf(e.stdout, "imported %s into %s\n", wxrFile, site)
	printf(e.stdout, "report: %s, in %s\n", noteSummary(imp.Report), fspath.Join(work, "import.txt"))
	return 0
}
