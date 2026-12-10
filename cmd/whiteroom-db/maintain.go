package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"time"

	"github.com/WhiteRoomLab/whiteroom/internal/dbmaint"
	"github.com/WhiteRoomLab/whiteroom/internal/dbschema"
	"github.com/WhiteRoomLab/whiteroom/internal/dbserver"
	"github.com/WhiteRoomLab/whiteroom/internal/logdb"
)

const initUsage = `Usage: whiteroom-db init [flags]

Make the data directory, which must be missing or empty, with the files of a store
that has no data yet; the parents that are missing are made too. "whiteroom-db
serve" serves it, and the first commit of its writer makes the first row.

With -config, the item data of the YAML file gives what -data leaves out; the file
may hold other items, which are checked and not used. Without it, no config file
is read.

Flags:
`

const compactUsage = `Usage: whiteroom-db compact [flags]

Write the state of the data directory as a new generation of its log, and remove
the old one. It drops the login records older than one year, and nothing else: the
tables, the objects and the other events, with their numbers, are those that the
directory had, but for what a deletion adds (the new start of the chain, the event
of the deletion and a mark).

A login record is as old as the mark that the daemon wrote at the end of its
commit. A commit that has no mark (one that a loss of events left without it) has the
time of the first mark after it in the log. The cutoff is one calendar year before
the earlier of the time of this command and the newest mark. The records go from the
oldest on, in the order of their numbers, and the command stops at the first that is
not older than the cutoff or has no mark after it. It first commits the new start of
the chain of the login records, so that "whiteroom doctor" checks the history from the
first record that remains. The activity log is never dropped.

The command also stops at a login record that does not follow the one before it, or
at an event that is no record: it keeps that record and the one before it, says
where on the standard output, and exits 0. "whiteroom doctor" tells what is wrong.

A compaction that stops before its end leaves the login records that it was to drop.
The next compact drops them, whatever their age, if they are exactly the records
before the chain start: each follows the one before it (holes that "whiteroom-db
repair" recorded and gaps that "whiteroom-db accept-break" accepted pass, one after
another), and they end where the chain start says: with the record before it, which
has the hash that the chain start has of it, or at holes and gaps that go on to the
first record that remains, or, if none is left, to the head of the login history, as
"whiteroom doctor" passes them (a hole or a gap that holds the chain start passes, and
one that ends with the record before it has that hash). The event of that deletion is
not needed; TIME is then the cutoff of that earlier run, or, if the store has lost the
event, the line says so. They go also when the command then stops at the first record
that remains (a break at it that is not accepted), which it keeps; the record before
it goes with them, since the chain start has its hash. If they are not exactly that,
it keeps them, and says where it stopped, as for a record that does not follow.

On the standard output it prints "compacted DATA", and, if it dropped login
records, "deleted the login records A to B, from before TIME" on a line of its own;
if it dropped only the records that an earlier deletion left, and the store has no
event of that deletion, "deleted the login records A to B, which the deletion of the
records before record K at TIME left; the store has no event of that deletion"; if it
dropped new records too, the usual line is followed by "the records A to M among them
were left by the deletion of the records before record K at TIME; the store has no
event of that deletion".

A data directory of an older table schema than this program's is compacted, and
no login record is dropped from it: the command says so on the standard output.
The first writer that connects through "whiteroom-db serve" (such as "whiteroom
serve admin") upgrades it; compact again then.

No daemon may have the data directory open: stop "whiteroom-db serve" on it first.
If one has, the command waits for about two seconds, and then fails without
changing anything.

After a sync has failed on the data directory (in the daemon, or in this
command), the command refuses the directory until the machine has restarted, and
says so on the standard error: what the sync was to write may be in the page
cache only. The refusal changes nothing. After the restart the command removes
the mark <DATA>/stopped, which the failure left, and says so on the standard
error. It also refuses a data directory that it cannot write in, where it could
not leave the mark.

With -config, the item data of the YAML file gives what -data leaves out; the file
may hold other items, which are checked and not used. Without it, no config file
is read.

Flags:
`

const gcUsage = `Usage: whiteroom-db gc [flags]

Remove the files of the data directory that its state does not need: the segments
of the log of other generations, the files of objects that no commit names, and
the temporary files that a failure or a crash left.

No daemon may have the data directory open: stop "whiteroom-db serve" on it first.
If one has, the command waits for about two seconds, and then fails without
changing anything.

After a sync has failed on the data directory (in the daemon, or in this
command), the command refuses the directory until the machine has restarted, and
says so on the standard error: what the sync was to write may be in the page
cache only. The refusal changes nothing. After the restart the command removes
the mark <DATA>/stopped, which the failure left, and says so on the standard
error. It also refuses a data directory that it cannot write in, where it could
not leave the mark.

With -config, the item data of the YAML file gives what -data leaves out; the file
may hold other items, which are checked and not used. Without it, no config file
is read.

Flags:
`

// storeOptions are the options of the engine of a store, which serve uses too.
func storeOptions() dbserver.Options {
	return dbserver.Options{Log: logdb.Options{Placement: logdb.Hybrid}}
}

// maintainOptions are storeOptions with the lines that the maintenance logs, on stderr after the name of command.
func maintainOptions(e env, command string) dbserver.Options {
	o := storeOptions()
	o.Logf = func(format string, args ...any) { printf(e.stderr, "%s: %s\n", command, fmt.Sprintf(format, args...)) }
	return o
}

// setup parses the arguments of init, compact, gc and check, reads the config file, and finds the data directory. If the
// command is to end, it returns false and the exit code.
func setup(name, usage string, args []string, e env) (data string, code int, ok bool) {
	_, data, code, ok = setupFlags(name, usage, args, e, nil)
	return data, code, ok
}

// setupFlags is setup for a command that has flags of its own (accept-break and repair), which add defines before the
// arguments are parsed. It returns the flags too, for the usage errors of the command.
func setupFlags(name, usage string, args []string, e env, add func(*flag.FlagSet)) (flags *flag.FlagSet, data string, code int, ok bool) {
	flags = newFlagSet(name, usage, e.stderr)
	var config, flagData string
	flags.StringVar(&config, "config", "", "read the settings from the YAML file `FILE`; the flags override them")
	flags.StringVar(&flagData, "data", "", "use the data directory `DIR` (required unless the config file has data)")
	if add != nil {
		add(flags)
	}
	if code, ok := parse(flags, args); !ok {
		return flags, "", code, false
	}
	cfg, ok := loadConfig(e.stderr, flags.Name(), config)
	if !ok {
		return flags, "", 2, false
	}
	data, _ = setting(flags, "data", flagData, cfg, "data", cfg.Data)
	if data == "" {
		return flags, "", usageError(flags, "no data directory: give -data DIR, or data in the config file"), false
	}
	return flags, data, 0, true
}

// failed prints the error err of command, "interrupted" for that of the context when it is done, and with the way out if
// the data directory is in use, and returns the exit code 1.
func failed(ctx context.Context, e env, command string, err error) int {
	switch {
	case ctx.Err() != nil && errors.Is(err, ctx.Err()):
		printf(e.stderr, "%s: interrupted\n", command)
	case errors.Is(err, dbmaint.ErrInUse):
		printf(e.stderr, "%s: %v; stop whiteroom-db serve on it first\n", command, err)
	default:
		printf(e.stderr, "%s: %v\n", command, err)
	}
	return 1
}

// runInit runs whiteroom-db init with args, those after init.
func runInit(ctx context.Context, args []string, e env) int {
	data, code, ok := setup("whiteroom-db init", initUsage, args, e)
	if !ok {
		return code
	}
	if err := dbserver.CreateDir(data, storeOptions()); err != nil {
		return failed(ctx, e, "whiteroom-db init", err)
	}
	printf(e.stdout, "created the data directory %s\n", data)
	return 0
}

// runCompact runs whiteroom-db compact with args, those after compact.
func runCompact(ctx context.Context, args []string, e env) int {
	data, code, ok := setup("whiteroom-db compact", compactUsage, args, e)
	if !ok {
		return code
	}
	var deleted dbmaint.CompactResult
	err := dbmaint.Maintain(ctx, data, maintainOptions(e, "whiteroom-db compact"), func(m *logdb.Maintenance) (err error) {
		deleted, err = dbmaint.CompactLogin(ctx, m, time.Now())
		return err
	})
	if err != nil {
		return failed(ctx, e, "whiteroom-db compact", err)
	}
	printf(e.stdout, "compacted %s\n", data)
	if deleted.Schema != 0 {
		printf(e.stdout, "kept the login records older than one year: the store has the table schema %d, and the first writer that "+
			"connects through whiteroom-db serve (whiteroom serve admin, for one) upgrades it to %d\n", deleted.Schema, dbschema.TableVersion)
	}
	switch {
	case deleted.First != 0 && !deleted.LeftBy.IsZero() && deleted.LeftLast == deleted.Last:
		printf(e.stdout, "deleted the login records %d to %d, which the deletion of the records before record %d at %s left; "+
			"the store has no event of that deletion\n", deleted.First, deleted.Last, deleted.LeftBefore,
			deleted.LeftBy.UTC().Format(time.RFC3339))
	case deleted.First != 0:
		printf(e.stdout, "deleted the login records %d to %d, from before %s\n", deleted.First, deleted.Last,
			deleted.Cutoff.UTC().Format(time.RFC3339))
		if !deleted.LeftBy.IsZero() {
			printf(e.stdout, "the records %d to %d among them were left by the deletion of the records before record %d at %s; "+
				"the store has no event of that deletion\n", deleted.First, deleted.LeftLast, deleted.LeftBefore,
				deleted.LeftBy.UTC().Format(time.RFC3339))
		}
	}
	if deleted.Stopped != "" {
		printf(e.stdout, "the deletion of login records stopped at %s; check the store with whiteroom doctor\n", deleted.Stopped)
	}
	return 0
}

// runGC runs whiteroom-db gc with args, those after gc.
func runGC(ctx context.Context, args []string, e env) int {
	data, code, ok := setup("whiteroom-db gc", gcUsage, args, e)
	if !ok {
		return code
	}
	var res logdb.GCResult
	err := dbmaint.Maintain(ctx, data, maintainOptions(e, "whiteroom-db gc"), func(m *logdb.Maintenance) (err error) {
		res, err = m.CollectGarbage(ctx)
		return err
	})
	if err != nil {
		return failed(ctx, e, "whiteroom-db gc", err)
	}
	printf(e.stdout, "collected garbage in %s: %d segments, %d object files, %d temporary files\n", data, res.Segments,
		res.Objects, res.Temps)
	return 0
}
