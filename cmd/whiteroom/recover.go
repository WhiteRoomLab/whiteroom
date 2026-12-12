package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"

	"github.com/WhiteRoomLab/whiteroom/internal/store"
)

const recoverUsage = `Usage: whiteroom recover [flags] -from DIR

Restore the objects and the originals that the store has lost, from a copy of it that
the daemon whose sockets are in the directory of -from serves. After whiteroom-db
repair has dropped an object that could not be read, or when a file of an original is
gone, the rows of the documents, the versions and the revisions still point at the
object, and a media document at the original, and whiteroom doctor reports them. The
command reads the same rows, in every version, and puts back what the copy has with the
hash that the row or the media document gives, and nothing else: an object only if the
SHA-256 hash of its data in the copy is that hash, and an original only if the copy
reads it to its end with the hash of its name. What the copy does not have, or has with
other data, stays lost, and whiteroom doctor goes on reporting it.

The usual way is to run whiteroom-db repair -apply -keep DIR on the data directory, which
drops the objects that cannot be read, to start the daemon again, and then to run this
command with a copy that whiteroom backup has made: check the copy with whiteroom-db
check -data COPY, and run whiteroom-db serve -data COPY -db OTHER on it, with another
directory of sockets than that of the store, and give OTHER as -from. A daemon changes
the data directory that it serves (it cuts a torn end of the log when it opens, and
writes a checkpoint when it closes), which is why the copy is checked first, and why it
is a copy. The copy that whiteroom-db repair -keep has made is damaged, so it cannot
serve for this. Any copy will do, and the command may be run again with another, which
restores what it has.

What no copy has can be accepted with whiteroom accept-loss, which marks it as lost and mends
the documents that need it. The command does not tell what is marked, and does not count it
for the exit code, if the copy does not have it; if the copy has it, the command puts it back,
as for any other, and removes the mark.

The command connects to the daemon of the copy as a reader, and then to the daemon of
-db as the writer of the store, so it fails while a whiteroom serve admin is connected as
the writer: stop that first, and leave the daemons running. The admin API does not do
this: the copy is a data directory and a second daemon.

An object that the storage engine of the store still has, and cannot read, is not
restored, but told, with the advice to run whiteroom-db repair, which drops it: restore it
after that. The originals are written first, and then the objects, in commits of at most
64 MiB of objects (a daemon whose -max-staged is lower refuses them: raise it), each with
one record store.recover in the activity log, which has the number of the objects, and in
the first the number of the originals, and no hash. If the command stops, what it has
restored stays, and it can be run again.

The standard output has a line for each thing, with no key or value of a row and no data of
an object or of an original; REFS is the first row or media version that points at it,
and ", and N more" if there are more:

  recovered: object HASH (REFS)     an object that is put back
  recovered: original HASH (REFS)   an original that is put back
  lost: object HASH (REFS): WHY     an object that is not put back: the copy does not
                                    have it or has other data for it, or the store has
                                    it and cannot read it
  lost: original HASH (REFS): WHY   an original that the copy does not have or has with
                                    other data
  lost: the original of REFS: ...   the object of the medium is lost, so the hash of its
                                    original is not known

and then the last line, which tells that there was nothing to restore, or how many objects
and originals have been restored and, if there are any, how many things are still lost.
The exit code is 0 if nothing is lost any more, 1 if something is still lost or the command
failed (the reason is on the standard error, after "whiteroom recover:"), and 2 for a usage
error.

With -config, the item db of the YAML file gives what -db leaves out; the other items are
checked and not used: one file may be shared with whiteroom-db. -from is a flag only.
Without -config, no config file is read.

Flags:
`

// runRecover runs whiteroom recover with args, those after recover.
func runRecover(ctx context.Context, args []string, e env) int {
	flags := flag.NewFlagSet("whiteroom recover", flag.ContinueOnError)
	flags.SetOutput(e.stderr)
	flags.Usage = func() {
		printf(flags.Output(), "%s", recoverUsage)
		flags.PrintDefaults()
	}
	var configFile, dbDir, from string
	flags.StringVar(&configFile, "config", "", "read the settings from the YAML file `FILE`; the flags override them")
	flags.StringVar(&dbDir, "db", "", "restore into the store of the daemon whose sockets are in the directory `DIR` (default db of the config "+
		"file)")
	flags.StringVar(&from, "from", "", "restore from the copy that the daemon whose sockets are in the directory `DIR` serves")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	switch {
	case flags.NArg() > 0:
		return usageError(flags, "unexpected argument %q: the command takes flags only", flags.Arg(0))
	case from == "":
		return usageError(flags, "no copy: give -from DIR, the directory of the sockets of a daemon on a copy of the data directory")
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

	// The copy first, so that a copy that cannot be reached leaves the store as it is: no lock of the writer, no upgrade of the tables.
	copyStore, err := store.OpenReader(ctx, dbDialer(from))
	if err != nil {
		p.printError(ctx, err)
		return 1
	}
	s, err := store.Open(ctx, dbDialer(db))
	if err != nil {
		p.printError(ctx, errors.Join(err, copyStore.Close()))
		adviseOnLock(e.stderr, flags.Name(), err, "")
		return 1
	}
	res, err := s.Recover(ctx, copyStore, func(l store.Lost) { printf(e.stdout, "%s\n", oneLine.Replace(recoverLine(l))) })
	if err = errors.Join(err, s.Close(), copyStore.Close()); err != nil {
		p.printError(ctx, err)
		return 1
	}
	return recoverSummary(e, res, db, from)
}

// recoverSummary prints the last line of whiteroom recover, which tells res, the result of Recover in the store of the daemon
// db from the copy of the daemon from, and returns the exit code.
func recoverSummary(e env, res store.RecoverResult, db, from string) int {
	did := count(res.Objects, "object") + " and " + count(res.Originals, "original")
	switch {
	case res.Left == 0 && res.Objects == 0 && res.Originals == 0:
		printf(e.stdout, "nothing to recover in %s\n", db)
		return 0
	case res.Left == 0:
		printf(e.stdout, "recovered %s in %s from %s\n", did, db, from)
		return 0
	}
	still := fmt.Sprintf("%d things are", res.Left)
	if res.Left == 1 {
		still = "1 thing is"
	}
	printf(e.stdout, "recovered %s in %s from %s; %s still lost: whiteroom doctor reports them\n", did, db, from, still)
	return 1
}

// recoverLine returns the line that tells l, which has no key or value of a row, no data of an object or of an original.
func recoverLine(l store.Lost) string {
	kind := "object"
	if l.Original {
		kind = "original"
	}
	what := kind + " " + l.Hash + " (" + recoverRefs(l.Refs) + ")"
	switch l.State {
	case store.RecoverRestored:
		return "recovered: " + what
	case store.RecoverNotInCopy:
		return "lost: " + what + ": the copy does not have it"
	case store.RecoverOtherInCopy:
		return "lost: " + what + ": " + l.Detail
	case store.RecoverUnreadable:
		return "lost: " + what + ": the store has it but cannot read it (" + l.Detail +
			"); whiteroom-db repair drops it, and then whiteroom recover restores it"
	case store.RecoverUnknownOriginal:
		return "lost: the original of " + recoverRefs(l.Refs) + ": the object of the medium is lost, so the hash of the original is not known"
	}
	return "lost: " + what
}

// recoverRefs returns the first of refs, and how many more there are.
func recoverRefs(refs []string) string {
	switch len(refs) {
	case 0:
		return ""
	case 1:
		return refs[0]
	}
	return fmt.Sprintf("%s, and %d more", refs[0], len(refs)-1)
}
