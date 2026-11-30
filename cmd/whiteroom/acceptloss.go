package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"strconv"

	"github.com/WhiteRoomLab/whiteroom/internal/store"
)

const acceptLossUsage = `Usage: whiteroom accept-loss [flags]

Accept what the store has lost and no copy has. After whiteroom-db repair has dropped an
object that could not be read, or when a file of an original is gone, the rows of the
documents, the versions and the revisions still point at the object, and a media document
at the original, and whiteroom doctor reports them. whiteroom recover puts back what a copy
has. What no copy has stays lost, and a document whose current version is lost, or whose
published revision or original is, cannot be read: a build from the store fails. This
command mends those documents with what the store still has, and marks what is lost, so
that whiteroom doctor tells it as a note and not as a problem, and whiteroom recover leaves
it, unless a copy has it.

Without -apply, the command shows what it would do, and writes nothing. With -apply, it
does it:

  - A document whose current version is lost, a medium whose original is lost, and an entry
    whose published or scheduled revision is lost, is saved again with the newest earlier
    version that can be read and needs nothing that is lost, as a new version by the user
    who saved that version (revert). If there is none, or the version before it is a
    deletion, the document is deleted, by the user who saved the lost version (delete). The
    settings document cannot be deleted, so it is left, and the store has to be restored
    from a copy (left).
  - An entry whose last revision is lost gets a copy of its newest revision that can be
    read, as a new revision, by the user who saved that revision (copy). An entry that has
    no revision that can be read is deleted.
  - Every object that the store lacks, and every original that it lacks or has with other
    data than its name says, is marked as lost in the table lost (mark). An earlier version
    that is lost, an earlier revision, and an original that only an earlier version needs
    are not mended, but marked.

A document that is mended has a record store.revert in the activity log, and the marks have
a record store.acceptLoss for each commit, with the number of the objects, of the originals
and of the marks that are removed, and no hash. A mark of an object or of an original that
the store has again is removed.

If the store has an object in its state that it cannot read, which whiteroom-db repair
drops, the command writes nothing, with -apply too: it tells the object, and the repair
must come first.

The usual way is to run whiteroom-db repair -apply -keep DIR on the data directory, to start
the daemon again, to run whiteroom recover with a copy that has something, and then to run
this command without -apply, to see what it does, and with -apply. If a copy may have what
the store lacks, run whiteroom recover before -apply: -apply goes back to an earlier version
also for a document whose current version the copy has, and what whiteroom recover restores
afterwards is then an earlier version, so the current version stays the one that is saved
again. The command uses no copy.

The command connects to the daemon of -db as the writer of the store, so it fails while a
whiteroom serve admin is connected as the writer: stop that first, and leave the daemon
running. The admin API does not do this: it is a maintenance of a store that has been
repaired. After -apply, what is published is what the versions that are saved again say, the
start build of whiteroom serve admin and a build with -db publish it, and the pages of a
document that is deleted are gone. A document that refers to a deleted one is a problem of
the site, which whiteroom doctor SITE and a build report, and which the admin API mends.

The standard output has a line for each thing, with no key or value of a row and no data of
an object or of an original, in this order: the documents, in the order of their kinds and
IDs (an entry's revert or delete before its copy), the marks, the objects first and then the
originals, each in the order of the hashes, and the thing that is left. WHAT is "version N",
"the published revision REV", "the scheduled revision REV", "the original HASH" or "the last
revision REV", whichever is lost; with -apply, the line of a revert ends with " as version P",
that of a delete with "; deleted as version P", and that of a copy with " as revision R", the
version or the revision that has been added; REFS is the first row or media version that
points at the object or at the original, and ", and N more" if there are more:

  revert: KIND ID: WHAT is lost; version M is saved again
  delete: KIND ID: WHAT is lost, and no earlier version can be read
  delete: entry ID: the last revision REV is lost, and no revision can be read
  copy: entry ID: the last revision REV is lost; revision R is saved again
  mark: object HASH (REFS)
  mark: original HASH (REFS)
  left: settings: version N is lost, and no earlier version can be read: restore the store
        from a copy
  left: object HASH (REFS): the store has it but cannot read it (WHY); whiteroom-db repair
        drops it, and then whiteroom accept-loss accepts it

and then the last line, which tells that there is nothing to accept, or how many things there
are to accept (the lines of revert, delete, copy and mark), or that they are accepted; if the
store has again an object or an original that was marked lost, how many marks -apply removes,
or has removed, which have no line of their own (a mark that stays hides the loss of the thing
if it is lost again, so run -apply); and, if there are any, how many things are left (the
lines of left), which whiteroom doctor goes on reporting:

  nothing to accept in DB
  N things to accept in DB; whiteroom accept-loss -apply accepts them
  accepted N things in DB
  ...; whiteroom accept-loss -apply removes K marks of things that the store has again
  ...; removed K marks of things that the store has again
  ...; K things are left: whiteroom doctor reports them

The exit code is 0 if nothing is left, 1 if something is left or the command failed (the
reason is on the standard error, after "whiteroom accept-loss:", with no last line), and 2
for a usage error. The command can be run again: what it has written stays, and it finds
nothing more to accept.

With -config, the item db of the YAML file gives what -db leaves out; the other items are
checked and not used: one file may be shared with whiteroom-db. Without -config, no config
file is read.

Flags:
`

// runAcceptLoss runs whiteroom accept-loss with args, those after accept-loss.
func runAcceptLoss(ctx context.Context, args []string, e env) int {
	flags := flag.NewFlagSet("whiteroom accept-loss", flag.ContinueOnError)
	flags.SetOutput(e.stderr)
	flags.Usage = func() {
		printf(flags.Output(), "%s", acceptLossUsage)
		flags.PrintDefaults()
	}
	var configFile, dbDir string
	var apply bool
	flags.StringVar(&configFile, "config", "", "read the settings from the YAML file `FILE`; the flags override them")
	flags.StringVar(&dbDir, "db", "", "accept the loss in the store of the daemon whose sockets are in the directory `DIR` (default db of the "+
		"config file)")
	flags.BoolVar(&apply, "apply", false, "write what the command shows; without it, the command only shows it")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() > 0 {
		return usageError(flags, "unexpected argument %q: the command takes flags only", flags.Arg(0))
	}
	cfg, err := loadConfig(configFile)
	if err != nil {
		printConfigError(e.stderr, flags.Name(), err)
		return 2
	}
	db := cmp.Or(dbDir, cfg.db)
	if db == "" {
		return usageError(flags, errNoDB)
	}
	p := errorPrinter{w: e.stderr, command: flags.Name()}

	s, err := store.Open(ctx, dbDialer(db))
	if err != nil {
		p.printError(ctx, err)
		adviseOnLock(e.stderr, flags.Name(), err, "")
		return 1
	}
	res, err := s.AcceptLoss(ctx, store.AcceptLossOptions{Apply: apply}, func(l store.Loss) {
		printf(e.stdout, "%s\n", oneLine.Replace(lossLine(l, apply)))
	})
	if err = errors.Join(err, s.Close()); err != nil {
		p.printError(ctx, err)
		return 1
	}
	return acceptSummary(e, res, db, apply)
}

// acceptSummary prints the last line of whiteroom accept-loss, which tells res, the result of AcceptLoss in the store of the
// daemon db, which has been done if apply is true, and returns the exit code.
func acceptSummary(e env, res store.AcceptLossResult, db string, apply bool) int {
	things := res.Reverted + res.Deleted + res.Copied + res.Objects + res.Originals
	var line string
	switch {
	case things == 0:
		line = "nothing to accept in " + db
	case apply:
		line = fmt.Sprintf("accepted %s in %s", count(things, "thing"), db)
	default:
		them := "them"
		if things == 1 {
			them = "it"
		}
		line = fmt.Sprintf("%s to accept in %s; whiteroom accept-loss -apply accepts %s", count(things, "thing"), db, them)
	}
	if res.Unmarked > 0 {
		marks := count(res.Unmarked, "mark") + " of things that the store has again"
		if apply {
			line += "; removed " + marks
		} else {
			line += "; whiteroom accept-loss -apply removes " + marks
		}
	}
	if res.Left == 0 {
		printf(e.stdout, "%s\n", line)
		return 0
	}
	still := fmt.Sprintf("%d things are", res.Left)
	if res.Left == 1 {
		still = "1 thing is"
	}
	printf(e.stdout, "%s; %s left: whiteroom doctor reports them\n", line, still)
	return 1
}

// lossLine returns the line that tells l, with no key or value of a row and no data of an object or of an original. If apply is
// true, l has been done, and the line of a document tells the version or the revision that has been added.
func lossLine(l store.Loss, apply bool) string {
	switch l.Action {
	case store.LossRevert:
		line := "revert: " + lossLabel(l) + ": " + lossWhat(l) + "; version " + strconv.FormatInt(l.From, 10) + " is saved again"
		if apply {
			line += " as version " + strconv.FormatInt(l.Seq, 10)
		}
		return line
	case store.LossDelete:
		why := "no earlier version can be read"
		if l.Lost == lostLatest {
			why = "no revision can be read"
		}
		line := "delete: " + lossLabel(l) + ": " + lossWhat(l) + ", and " + why
		if apply {
			line += "; deleted as version " + strconv.FormatInt(l.Seq, 10)
		}
		return line
	case store.LossCopyRevision:
		line := "copy: " + lossLabel(l) + ": " + lossWhat(l) + "; revision " + l.FromRevision + " is saved again"
		if apply {
			line += " as revision " + l.Revision
		}
		return line
	case store.LossMark:
		return "mark: " + lossThing(l) + " " + l.Hash + " (" + recoverRefs(l.Refs) + ")"
	case store.LossLeave:
		if l.Hash != "" {
			return "left: " + lossThing(l) + " " + l.Hash + " (" + recoverRefs(l.Refs) + "): the store has it but cannot read it (" + l.Detail +
				"); whiteroom-db repair drops it, and then whiteroom accept-loss accepts it"
		}
		return "left: " + lossLabel(l) + ": " + lossWhat(l) + ", and " + l.Detail
	}
	return "left: " + lossLabel(l)
}

// The values of Loss.Lost that name a revision, which store does not export.
const (
	lostPublished = "publishedRevision"
	lostScheduled = "scheduledRevision"
	lostOriginal  = "original"
	lostLatest    = "latestRevision"
)

// lossLabel returns the kind and the ID of the document of l, the kind only for the settings document.
func lossLabel(l store.Loss) string {
	if l.ID == "" {
		return string(l.Kind)
	}
	return string(l.Kind) + " " + l.ID
}

// lossWhat returns what the document of l needs and the store lacks.
func lossWhat(l store.Loss) string {
	switch l.Lost {
	case lostPublished:
		return "the published revision " + l.LostRef + " is lost"
	case lostScheduled:
		return "the scheduled revision " + l.LostRef + " is lost"
	case lostOriginal:
		return "the original " + l.LostRef + " is lost"
	case lostLatest:
		return "the last revision " + l.LostRef + " is lost"
	}
	return "version " + strconv.FormatInt(l.LostSeq, 10) + " is lost"
}

// lossThing returns "original" for the original of a medium that l names, "object" for an object.
func lossThing(l store.Loss) string {
	if l.Original {
		return "original"
	}
	return "object"
}
