package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/WhiteRoomLab/whiteroom/internal/account"
	"github.com/WhiteRoomLab/whiteroom/internal/build"
	"github.com/WhiteRoomLab/whiteroom/internal/content"
	"github.com/WhiteRoomLab/whiteroom/internal/store"
)

// testEnv is the env of a command with the standard input stdin, which writes to stdout and stderr, makes the accounts
// with cheap password hashes, and gets no minute.
func testEnv(stdin io.Reader, stdout, stderr io.Writer) env {
	return env{
		stdin: stdin, stdout: stdout, stderr: stderr,
		newAccounts: func(s *store.Store) (*account.Manager, error) { return account.NewWithIterations(s, 1) },
		ticks:       func() (<-chan time.Time, func()) { return nil, func() {} },
	}
}

// runCmd runs the command with args and an empty standard input, and returns its exit code and what it has written to
// stdout and stderr.
func runCmd(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	return runCmdIn(t, strings.NewReader(""), args...)
}

// runCmdIn is runCmd with the standard input stdin.
func runCmdIn(t *testing.T, stdin io.Reader, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var o, e bytes.Buffer
	code = run(t.Context(), args, testEnv(stdin, &o, &e))
	return code, o.String(), e.String()
}

// TestRun checks the exit codes and the output of the command for the usage and for errors in the arguments, none of
// which builds or serves.
func TestRun(t *testing.T) {
	code, stdout, help := runCmd(t, "build", "-h")
	if code != 0 || stdout != "" || !strings.HasPrefix(help, buildUsage) {
		t.Fatalf("whiteroom build -h = %d, with stdout %q and stderr:\n%s\nwant 0, and the usage on stderr", code, stdout,
			help)
	}
	for _, name := range []string{"-cache DIR", "-config FILE", "-db DIR", "-memory MiB", "-out DIR", "-theme DIR", "-url URL", "-workers N"} {
		if !strings.Contains(help, "\n  "+name+"\n") {
			t.Errorf("the usage of whiteroom build has no flag %s:\n%s", name, help)
		}
	}
	if strings.Contains(help, "-data") {
		t.Errorf("the usage of whiteroom build has the flag -data, which is gone:\n%s", help)
	}
	code, stdout, serveHelp := runCmd(t, "serve", "public", "-h")
	if code != 0 || stdout != "" || !strings.HasPrefix(serveHelp, servePublicUsage) {
		t.Fatalf("whiteroom serve public -h = %d, with stdout %q and stderr:\n%s\nwant 0, and the usage on stderr", code,
			stdout, serveHelp)
	}
	if !strings.Contains(serveHelp, "\n  -addr ADDR\n") || !strings.Contains(serveHelp, `(default "127.0.0.1:8080")`) {
		t.Errorf("the usage of whiteroom serve public has no flag -addr ADDR with its default:\n%s", serveHelp)
	}

	code, stdout, adminHelp := runCmd(t, "serve", "admin", "-h")
	if code != 0 || stdout != "" || !strings.HasPrefix(adminHelp, serveAdminUsage) {
		t.Fatalf("whiteroom serve admin -h = %d, with stdout %q and stderr:\n%s\nwant 0, and the usage on stderr", code,
			stdout, adminHelp)
	}
	for _, name := range []string{"-addr ADDR", "-cache DIR", "-config FILE", "-db DIR", "-memory MiB", "-origin URL", "-out DIR",
		"-socket PATH", "-theme DIR", "-tmp DIR", "-trusted-proxy PREFIX", "-url URL", "-workers N"} {
		if !strings.Contains(adminHelp, "\n  "+name+"\n") {
			t.Errorf("the usage of whiteroom serve admin has no flag %s:\n%s", name, adminHelp)
		}
	}
	if strings.Contains(adminHelp, "-data") {
		t.Errorf("the usage of whiteroom serve admin has the flag -data, which is gone:\n%s", adminHelp)
	}
	if !strings.Contains(adminHelp, defaultAdminAddr) {
		t.Errorf("the usage of whiteroom serve admin does not tell the default of -addr, %s:\n%s", defaultAdminAddr, adminHelp)
	}
	if !strings.Contains(usage, "\n  whiteroom serve admin [flags] [SITE]\n") {
		t.Errorf("the list of the commands has no whiteroom serve admin:\n%s", usage)
	}

	code, stdout, rollbackHelp := runCmd(t, "rollback", "-h")
	if code != 0 || stdout != "" || rollbackHelp != rollbackUsage {
		t.Fatalf("whiteroom rollback -h = %d, with stdout %q and stderr:\n%s\nwant 0, and the usage on stderr", code, stdout,
			rollbackHelp)
	}
	for _, line := range []string{"whiteroom rollback OUT [RELEASE]", "whiteroom build -db DIR [flags] [SITE]"} {
		if !strings.Contains(usage, "\n  "+line+"\n") {
			t.Errorf("the list of the commands has no %s:\n%s", line, usage)
		}
	}

	code, stdout, backupHelp := runCmd(t, "backup", "-h")
	if code != 0 || stdout != "" || !strings.HasPrefix(backupHelp, backupUsage) {
		t.Fatalf("whiteroom backup -h = %d, with stdout %q and stderr:\n%s\nwant 0, and the usage on stderr", code, stdout,
			backupHelp)
	}
	for _, name := range []string{"-config FILE", "-db DIR"} {
		if !strings.Contains(backupHelp, "\n  "+name+"\n") {
			t.Errorf("the usage of whiteroom backup has no flag %s:\n%s", name, backupHelp)
		}
	}
	if !strings.Contains(usage, "\n  whiteroom backup [flags] DEST\n") || !strings.Contains(usage, `"whiteroom backup -h"`) {
		t.Errorf("the list of the commands has no whiteroom backup:\n%s", usage)
	}

	code, stdout, doctorHelp := runCmd(t, "doctor", "-h")
	if code != 0 || stdout != "" || !strings.HasPrefix(doctorHelp, doctorUsage) {
		t.Fatalf("whiteroom doctor -h = %d, with stdout %q and stderr:\n%s\nwant 0, and the usage on stderr", code, stdout,
			doctorHelp)
	}
	for _, name := range []string{"-config FILE", "-db DIR", "-heads FILE", "-theme DIR", "-url URL"} {
		if !strings.Contains(doctorHelp, "\n  "+name+"\n") {
			t.Errorf("the usage of whiteroom doctor has no flag %s:\n%s", name, doctorHelp)
		}
	}
	if !strings.Contains(usage, "\n  whiteroom doctor [flags] [SITE]\n") || !strings.Contains(usage, `"whiteroom doctor -h"`) {
		t.Errorf("the list of the commands has no whiteroom doctor:\n%s", usage)
	}

	code, stdout, recoverHelp := runCmd(t, "recover", "-h")
	if code != 0 || stdout != "" || !strings.HasPrefix(recoverHelp, recoverUsage) {
		t.Fatalf("whiteroom recover -h = %d, with stdout %q and stderr:\n%s\nwant 0, and the usage on stderr", code, stdout,
			recoverHelp)
	}
	for _, name := range []string{"-config FILE", "-db DIR", "-from DIR"} {
		if !strings.Contains(recoverHelp, "\n  "+name+"\n") {
			t.Errorf("the usage of whiteroom recover has no flag %s:\n%s", name, recoverHelp)
		}
	}
	if !strings.Contains(usage, "\n  whiteroom recover [flags] -from DIR\n") || !strings.Contains(usage, `"whiteroom recover -h"`) {
		t.Errorf("the list of the commands has no whiteroom recover:\n%s", usage)
	}

	code, stdout, acceptHelp := runCmd(t, "accept-loss", "-h")
	if code != 0 || stdout != "" || !strings.HasPrefix(acceptHelp, acceptLossUsage) {
		t.Fatalf("whiteroom accept-loss -h = %d, with stdout %q and stderr:\n%s\nwant 0, and the usage on stderr", code, stdout,
			acceptHelp)
	}
	for _, name := range []string{"-all-originals-lost", "-apply", "-config FILE", "-db DIR"} {
		if !strings.Contains(acceptHelp, "\n  "+name+"\n") {
			t.Errorf("the usage of whiteroom accept-loss has no flag %s:\n%s", name, acceptHelp)
		}
	}
	if strings.Contains(acceptHelp, "\n  -from") {
		t.Errorf("the usage of whiteroom accept-loss has the flag -from:\n%s", acceptHelp)
	}
	if !strings.Contains(usage, "\n  whiteroom accept-loss [flags]\n") || !strings.Contains(usage, `"whiteroom accept-loss -h"`) {
		t.Errorf("the list of the commands has no whiteroom accept-loss:\n%s", usage)
	}

	code, stdout, resetHelp := runCmd(t, "account", "reset", "-h")
	if code != 0 || stdout != "" || !strings.HasPrefix(resetHelp, accountResetUsage) {
		t.Fatalf("whiteroom account reset -h = %d, with stdout %q and stderr:\n%s\nwant 0, and the usage on stderr", code, stdout,
			resetHelp)
	}
	code, stdout, deleteHelp := runCmd(t, "account", "delete", "-h")
	if code != 0 || stdout != "" || !strings.HasPrefix(deleteHelp, accountDeleteUsage) {
		t.Fatalf("whiteroom account delete -h = %d, with stdout %q and stderr:\n%s\nwant 0, and the usage on stderr", code, stdout,
			deleteHelp)
	}
	for _, help := range []struct{ command, text string }{{"reset", resetHelp}, {"delete", deleteHelp}} {
		for _, name := range []string{"-config FILE", "-db DIR"} {
			if !strings.Contains(help.text, "\n  "+name+"\n") {
				t.Errorf("the usage of whiteroom account %s has no flag %s:\n%s", help.command, name, help.text)
			}
		}
		if strings.Contains(help.text, "-password") {
			t.Errorf("the usage of whiteroom account %s has a flag for the password:\n%s", help.command, help.text)
		}
	}
	for _, line := range []string{"whiteroom account reset [flags] LOGIN", "whiteroom account delete [flags] ID"} {
		if !strings.Contains(usage, "\n  "+line+"\n") {
			t.Errorf("the list of the commands has no %s:\n%s", line, usage)
		}
	}
	for _, name := range []string{`"whiteroom account reset -h"`, `"whiteroom account delete -h"`} {
		if !strings.Contains(usage, name) {
			t.Errorf("the list of the commands does not name %s:\n%s", name, usage)
		}
	}

	code, stdout, initHelp := runCmd(t, "init", "-h")
	if code != 0 || stdout != "" || !strings.HasPrefix(initHelp, initUsage) {
		t.Fatalf("whiteroom init -h = %d, with stdout %q and stderr:\n%s\nwant 0, and the usage on stderr", code, stdout,
			initHelp)
	}
	for _, name := range []string{"-config FILE", "-db DIR", "-email ADDRESS", "-login LOGIN", "-name NAME", "-theme DIR", "-url URL"} {
		if !strings.Contains(initHelp, "\n  "+name+"\n") {
			t.Errorf("the usage of whiteroom init has no flag %s:\n%s", name, initHelp)
		}
	}
	if !strings.Contains(usage, "\n  whiteroom init [flags] [SITE]\n") {
		t.Errorf("the list of the commands has no whiteroom init:\n%s", usage)
	}

	unknown := "whiteroom: unknown command \"nope\"\nRun \"whiteroom help\" for usage.\n"
	tooMany := "whiteroom build: too many arguments: give at most one SITE, after the flags\n" + help
	initUsageErr := func(msg string) string { return "whiteroom init: " + msg + "\n" + initHelp }
	admin := []string{"-login", "a", "-name", "b", "-email", "c@example.com"}
	withAdmin := func(more ...string) []string { return append(append([]string{"init"}, admin...), more...) }
	tooManyInit := initUsageErr("too many arguments: give at most one SITE, after the flags")
	tooManyOuts := "whiteroom serve public: too many arguments: give at most one OUT, after the flags\n" + serveHelp
	adminErr := func(msg string) string { return "whiteroom serve admin: " + msg + "\n" + adminHelp }
	rollbackErr := func(msg string) string { return "whiteroom rollback: " + msg + "\n" + rollbackHelp }
	backupErr := func(msg string) string { return "whiteroom backup: " + msg + "\n" + backupHelp }
	doctorErr := func(msg string) string { return "whiteroom doctor: " + msg + "\n" + doctorHelp }
	recoverErr := func(msg string) string { return "whiteroom recover: " + msg + "\n" + recoverHelp }
	acceptErr := func(msg string) string { return "whiteroom accept-loss: " + msg + "\n" + acceptHelp }
	resetErr := func(msg string) string { return "whiteroom account reset: " + msg + "\n" + resetHelp }
	deleteErr := func(msg string) string { return "whiteroom account delete: " + msg + "\n" + deleteHelp }
	memory := func(m string) string {
		return "whiteroom build: -memory " + m + " is out of range (0 to 8796093022207)\n" + help
	}
	badURL := "whiteroom %s: -url is not a valid site URL: must not end with \"/\"\n"
	missing := filepath.Join(t.TempDir(), "missing.yaml")
	_, openErr := os.Open(missing)
	broken := filepath.Join(t.TempDir(), "broken.yaml")
	if err := os.WriteFile(broken, []byte("data:\t/a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		args           []string
		code           int
		stdout, stderr string
	}{
		{nil, 2, "", usage},
		{[]string{"nope"}, 2, "", unknown},
		{[]string{"help"}, 0, usage, ""},
		{[]string{"-h"}, 0, usage, ""},
		{[]string{"-help"}, 0, usage, ""},
		{[]string{"--help"}, 0, usage, ""},
		{[]string{"build", "-x"}, 2, "", "flag provided but not defined: -x\n" + help},
		{[]string{"build", "-workers", "x"}, 2, "", "invalid value \"x\" for flag -workers: parse error\n" + help},
		{[]string{"build", "a", "b"}, 2, "", tooMany},
		{[]string{"build", "a", "-out", "b"}, 2, "", tooMany},
		{[]string{"build", "-memory", "-1"}, 2, "", memory("-1")},
		{[]string{"build", "-memory", "8796093022208"}, 2, "", memory("8796093022208")},
		{[]string{"build", "-workers", "-1"}, 2, "", "whiteroom build: -workers -1 is out of range (0 or more)\n" + help},
		{[]string{"build", "-db", "d", "-workers", "-1"}, 2, "",
			"whiteroom build: -workers -1 is out of range (0 or more)\n" + help},
		{[]string{"build", "-db", "d", "a", "b"}, 2, "", tooMany},
		{[]string{"build", "-config", missing}, 2, "", "whiteroom build: " + openErr.Error() + "\n"},
		{[]string{"build", "-config", broken}, 2, "", broken + ":1:6: tab characters are not allowed; use spaces\n"},
		{[]string{"build", "-url", "https://example.com/"}, 2, "", fmt.Sprintf(badURL, "build")},
		{[]string{"build", "-db", "d", "-url", "https://example.com/", "a"}, 2, "", fmt.Sprintf(badURL, "build")},
		{[]string{"init", "-x"}, 2, "", "flag provided but not defined: -x\n" + initHelp},
		{[]string{"init"}, 2, "", initUsageErr("-login is required")},
		{[]string{"init", "-login", "a"}, 2, "", initUsageErr("-name is required")},
		{[]string{"init", "-login", "a", "-name", "b"}, 2, "", initUsageErr("-email is required")},
		{withAdmin(), 2, "", initUsageErr(errNoDB)},
		{withAdmin("-db", "d", "x", "y"), 2, "", tooManyInit},
		{[]string{"init", "x", "y"}, 2, "", tooManyInit},
		{withAdmin("-db", "d", "-theme", "t"), 2, "",
			initUsageErr("-theme is for SITE: give the directory SITE of the site to import")},
		{withAdmin("-config", missing), 2, "", "whiteroom init: " + openErr.Error() + "\n"},
		{withAdmin("-config", broken), 2, "", broken + ":1:6: tab characters are not allowed; use spaces\n"},
		{withAdmin("-db", "d", "-url", "https://staging.example.com"), 2, "",
			initUsageErr("-url is for SITE: give the directory SITE of the site to import")},
		{withAdmin("-db", "d", "-url", "https://example.com/", "a"), 2, "", fmt.Sprintf(badURL, "init")},
		{[]string{"rollback"}, 2, "", rollbackErr("no output directory: give OUT")},
		{[]string{"rollback", "a", "b", "c"}, 2, "", rollbackErr("too many arguments: give OUT and at most one RELEASE")},
		{[]string{"rollback", "-x"}, 2, "", "flag provided but not defined: -x\n" + rollbackHelp},
		{[]string{"rollback", "-config", "c.yaml", "a"}, 2, "", "flag provided but not defined: -config\n" + rollbackHelp},
		{[]string{"rollback", "-data", "d", "a"}, 2, "", "flag provided but not defined: -data\n" + rollbackHelp},
		{[]string{"rollback", "-url", "https://staging.example.com", "a"}, 2, "", "flag provided but not defined: -url\n" + rollbackHelp},
		{[]string{"backup"}, 2, "", backupErr("no destination: give DEST, after the flags")},
		{[]string{"backup", "-db", "d"}, 2, "", backupErr("no destination: give DEST, after the flags")},
		{[]string{"backup", "-x", "d"}, 2, "", "flag provided but not defined: -x\n" + backupHelp},
		{[]string{"backup", "d"}, 2, "", backupErr(errNoDB)},
		{[]string{"backup", "-db", "d", "a", "b"}, 2, "", backupErr("too many arguments: give one DEST, after the flags")},
		{[]string{"backup", "a", "-db", "d"}, 2, "", backupErr("too many arguments: give one DEST, after the flags")},
		{[]string{"backup", "-url", "https://staging.example.com", "-db", "d", "a"}, 2, "",
			"flag provided but not defined: -url\n" + backupHelp},
		{[]string{"backup", "-config", missing, "d"}, 2, "", "whiteroom backup: " + openErr.Error() + "\n"},
		{[]string{"backup", "-config", broken, "d"}, 2, "", broken + ":1:6: tab characters are not allowed; use spaces\n"},
		{[]string{"doctor"}, 2, "", doctorErr(errNoDB)},
		{[]string{"doctor", "-db", "d", "a", "b"}, 2, "", doctorErr("too many arguments: give at most one SITE, after the flags")},
		{[]string{"doctor", "a", "-db", "d", "b"}, 2, "", doctorErr("too many arguments: give at most one SITE, after the flags")},
		{[]string{"doctor", "-db", "d", "-theme", "t"}, 2, "",
			doctorErr("-theme is for SITE: give the directory SITE of the site to check, or site in the config file")},
		{[]string{"doctor", "-theme", "t"}, 2, "", doctorErr(errNoDB)},
		{[]string{"doctor", "-x"}, 2, "", "flag provided but not defined: -x\n" + doctorHelp},
		{[]string{"doctor", "-db", "d", "-url", "https://staging.example.com"}, 2, "",
			doctorErr("-url is for SITE: give the directory SITE of the site to check, or site in the config file")},
		{[]string{"doctor", "-db", "d", "-url", "https://example.com/", "a"}, 2, "", fmt.Sprintf(badURL, "doctor")},
		{[]string{"doctor", "-heads"}, 2, "", "flag needs an argument: -heads\n" + doctorHelp},
		{[]string{"doctor", "-config", missing}, 2, "", "whiteroom doctor: " + openErr.Error() + "\n"},
		{[]string{"doctor", "-config", broken}, 2, "", broken + ":1:6: tab characters are not allowed; use spaces\n"},
		{[]string{"recover"}, 2, "", recoverErr("no copy: give -from DIR, the directory of the sockets of a daemon on a copy of the data directory")},
		{[]string{"recover", "-db", "d"}, 2, "", recoverErr("no copy: give -from DIR, the directory of the sockets of a daemon on a copy of the data directory")},
		{[]string{"recover", "-from", "c"}, 2, "", recoverErr(errNoDB)},
		{[]string{"recover", "-db", "d", "-from", "c", "x"}, 2, "", recoverErr("unexpected argument \"x\": the command takes flags only")},
		{[]string{"recover", "-x"}, 2, "", "flag provided but not defined: -x\n" + recoverHelp},
		{[]string{"recover", "-from"}, 2, "", "flag needs an argument: -from\n" + recoverHelp},
		{[]string{"recover", "-from", "c", "-config", missing}, 2, "", "whiteroom recover: " + openErr.Error() + "\n"},
		{[]string{"recover", "-from", "c", "-config", broken}, 2, "", broken + ":1:6: tab characters are not allowed; use spaces\n"},
		{[]string{"accept-loss"}, 2, "", acceptErr(errNoDB)},
		{[]string{"accept-loss", "-db", "d", "x"}, 2, "", acceptErr("unexpected argument \"x\": the command takes flags only")},
		{[]string{"accept-loss", "-x"}, 2, "", "flag provided but not defined: -x\n" + acceptHelp},
		{[]string{"accept-loss", "-from", "c", "-db", "d"}, 2, "", "flag provided but not defined: -from\n" + acceptHelp},
		{[]string{"accept-loss", "-config", missing}, 2, "", "whiteroom accept-loss: " + openErr.Error() + "\n"},
		{[]string{"accept-loss", "-config", broken}, 2, "", broken + ":1:6: tab characters are not allowed; use spaces\n"},
		{[]string{"account"}, 2, "", accountUsage},
		{[]string{"account", "nope"}, 2, "", "whiteroom account: unknown subcommand \"nope\"\nRun \"whiteroom help\" for usage.\n"},
		{[]string{"account", "-h"}, 0, accountUsage, ""},
		{[]string{"account", "help"}, 0, accountUsage, ""},
		{[]string{"account", "reset"}, 2, "", resetErr("no login name: give LOGIN, after the flags")},
		{[]string{"account", "reset", "-db", "d"}, 2, "", resetErr("no login name: give LOGIN, after the flags")},
		{[]string{"account", "reset", "a"}, 2, "", resetErr(errNoDB)},
		{[]string{"account", "reset", "-db", "d", "a", "b"}, 2, "", resetErr("too many arguments: give one LOGIN, after the flags")},
		{[]string{"account", "reset", "a", "-db", "d", "b"}, 2, "", resetErr("too many arguments: give one LOGIN, after the flags")},
		{[]string{"account", "reset", "-password", "x", "-db", "d", "a"}, 2, "",
			"flag provided but not defined: -password\n" + resetHelp},
		{[]string{"account", "reset", "-url", "https://staging.example.com", "-db", "d", "a"}, 2, "",
			"flag provided but not defined: -url\n" + resetHelp},
		{[]string{"account", "reset", "-config", missing, "a"}, 2, "", "whiteroom account reset: " + openErr.Error() + "\n"},
		{[]string{"account", "reset", "-config", broken, "a"}, 2, "", broken + ":1:6: tab characters are not allowed; use spaces\n"},
		{[]string{"account", "delete"}, 2, "", deleteErr("no account ID: give ID, after the flags")},
		{[]string{"account", "delete", "-db", "d"}, 2, "", deleteErr("no account ID: give ID, after the flags")},
		{[]string{"account", "delete", "a"}, 2, "", deleteErr(errNoDB)},
		{[]string{"account", "delete", "-db", "d", "a", "b"}, 2, "", deleteErr("too many arguments: give one ID, after the flags")},
		{[]string{"account", "delete", "a", "-db", "d", "b"}, 2, "", deleteErr("too many arguments: give one ID, after the flags")},
		{[]string{"account", "delete", "-password", "x", "-db", "d", "a"}, 2, "",
			"flag provided but not defined: -password\n" + deleteHelp},
		{[]string{"account", "delete", "-url", "https://staging.example.com", "-db", "d", "a"}, 2, "",
			"flag provided but not defined: -url\n" + deleteHelp},
		{[]string{"account", "delete", "-config", missing, "a"}, 2, "", "whiteroom account delete: " + openErr.Error() + "\n"},
		{[]string{"account", "delete", "-config", broken, "a"}, 2, "", broken + ":1:6: tab characters are not allowed; use spaces\n"},
		// -data is gone from the commands that connect to the daemon, and so is the item data for them: it is the daemon's.
		{withAdmin("-data", "d"), 2, "", "flag provided but not defined: -data\n" + initHelp},
		{[]string{"build", "-data", "d"}, 2, "", "flag provided but not defined: -data\n" + help},
		{[]string{"backup", "-data", "d", "a"}, 2, "", "flag provided but not defined: -data\n" + backupHelp},
		{[]string{"doctor", "-data", "d"}, 2, "", "flag provided but not defined: -data\n" + doctorHelp},
		{[]string{"recover", "-data", "d", "-from", "c"}, 2, "", "flag provided but not defined: -data\n" + recoverHelp},
		{[]string{"accept-loss", "-data", "d"}, 2, "", "flag provided but not defined: -data\n" + acceptHelp},
		{[]string{"account", "reset", "-data", "d", "a"}, 2, "", "flag provided but not defined: -data\n" + resetHelp},
		{[]string{"account", "delete", "-data", "d", "a"}, 2, "", "flag provided but not defined: -data\n" + deleteHelp},
		// -db: a flag that has no value, and one that has an empty value, which is no database.
		{[]string{"build", "-db"}, 2, "", "flag needs an argument: -db\n" + help},
		{withAdmin("-db", ""), 2, "", initUsageErr(errNoDB)},
		{[]string{"backup", "-db", "", "a"}, 2, "", backupErr(errNoDB)},
		{[]string{"doctor", "-db", ""}, 2, "", doctorErr(errNoDB)},
		{[]string{"recover", "-db", "", "-from", "c"}, 2, "", recoverErr(errNoDB)},
		{[]string{"accept-loss", "-db", ""}, 2, "", acceptErr(errNoDB)},
		{[]string{"account", "reset", "-db", "", "a"}, 2, "", resetErr(errNoDB)},
		{[]string{"account", "delete", "-db", "", "a"}, 2, "", deleteErr(errNoDB)},
		{[]string{"serve"}, 2, "", usage},
		{[]string{"serve", "-h"}, 0, usage, ""},
		{[]string{"serve", "help"}, 0, usage, ""},
		{[]string{"serve", "nope"}, 2, "", "whiteroom serve: unknown server \"nope\"\nRun \"whiteroom help\" for usage.\n"},
		{[]string{"serve", "admin"}, 2, "", adminErr(errNoDB)},
		{[]string{"serve", "admin", "-data", "d"}, 2, "", "flag provided but not defined: -data\n" + adminHelp},
		{[]string{"serve", "admin", "-db", "d", "a", "b"}, 2, "",
			adminErr("too many arguments: give at most one SITE, after the flags")},
		{[]string{"serve", "admin", "-db", "d", "-addr", "localhost:8081"}, 2, "",
			adminErr(`-addr "localhost:8081" is not a loopback IP address and a port, such as 127.0.0.1:8081 or [::1]:8081`)},
		{[]string{"serve", "admin", "-db", "d", "-addr", "127.0.0.1:8081", "-socket", "s"}, 2, "",
			adminErr("-addr and -socket are both given: give one of them, as the server listens on one")},
		{[]string{"serve", "admin", "-db", "d", "-socket", "s"}, 2, "",
			adminErr("no origin: a socket has no address that the origin can be made of: give -origin URL, or origin in the " +
				"config file")},
		{[]string{"serve", "admin", "-db", "d", "-socket", "", "-origin", "http://localhost"}, 2, "",
			adminErr("-socket must not be empty")},
		{[]string{"serve", "admin", "-db", "d", "-url", "https://example.com/"}, 2, "", fmt.Sprintf(badURL, "serve admin")},
		{[]string{"serve", "admin", "-config", missing}, 2, "", "whiteroom serve admin: " + openErr.Error() + "\n"},
		{[]string{"serve", "admin", "-config", broken}, 2, "", broken + ":1:6: tab characters are not allowed; use spaces\n"},
		{[]string{"serve", "public", "-x"}, 2, "", "flag provided but not defined: -x\n" + serveHelp},
		{[]string{"serve", "public", "-url", "https://staging.example.com"}, 2, "", "flag provided but not defined: -url\n" + serveHelp},
		{[]string{"serve", "public", "a", "b"}, 2, "", tooManyOuts},
		{[]string{"serve", "public", "a", "-addr", "b"}, 2, "", tooManyOuts},
	} {
		code, stdout, stderr := runCmd(t, tt.args...)
		if code != tt.code || stdout != tt.stdout || stderr != tt.stderr {
			t.Errorf("whiteroom %s = %d, with stdout:\n%s\nand stderr:\n%s\nwant %d, with stdout:\n%s\nand stderr:\n%s",
				strings.Join(tt.args, " "), code, stdout, stderr, tt.code, tt.stdout, tt.stderr)
		}
	}
}

// TestPrintError checks how the errors of builds print, a line for each: the problems of the site, with the paths of
// their files from the working directory, in the directory of -theme for those of the theme if it is given; each part
// of a join, also when one has problems; "interrupted" for the error of the context when it is done; and any other
// error after the name of the command.
func TestPrintError(t *testing.T) {
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	in := func(dir, file string) string { return filepath.Join(dir, filepath.FromSlash(file)) }
	missingTitle := &content.Error{
		File: "revisions/rev_01JB8Y6T2RG7M4XK9P2D5W8NQ3.json", Line: 1, Column: 1, Path: "/title", Msg: "missing title",
	}
	missingTitleLine := in("site", missingTitle.File) + ":1:1: /title: missing title"
	problems := content.Errors{
		missingTitle,
		{File: "theme", Msg: "no translation"},
		{File: "theme/templates/entry.html", Line: 2, Column: 3, Msg: "unexpected EOF"},
		{File: "themes/a.json", Msg: "not the theme"},
		{Path: "/url", Msg: "no file"},
	}
	storedProblems := content.Errors{
		missingTitle,
		{File: "site/schema.yaml", Line: 1, Column: 2, Msg: "not YAML"},
		{File: "site", Msg: "missing directory"},
		{File: "site/settings.json", Msg: "not found"},
		{File: "theme", Msg: "no translation"},
		{File: "theme/templates/entry.html", Line: 2, Column: 3, Msg: "unexpected EOF"},
		{File: "themes/a.json", Msg: "not the theme"},
		{Path: "/url", Msg: "no file"},
	}
	for _, tt := range []struct {
		what   string
		ctx    context.Context
		theme  string
		stored bool
		err    error
		want   []string
	}{
		{
			what:   "problems of a data directory",
			ctx:    t.Context(),
			stored: true,
			err:    storedProblems,
			want: []string{
				missingTitle.File + ":1:1: /title: missing title",
				in("site", "site/schema.yaml") + ":1:2: not YAML",
				in("site", "site") + ": missing directory",
				"site/settings.json: not found",
				in("site", "theme") + ": no translation",
				in("site", "theme/templates/entry.html") + ":2:3: unexpected EOF",
				"themes/a.json: not the theme",
				"/url: no file",
			},
		},
		{
			what:   "problems of a data directory with -theme",
			ctx:    t.Context(),
			theme:  "../example",
			stored: true,
			err:    storedProblems,
			want: []string{
				missingTitle.File + ":1:1: /title: missing title",
				in("site", "site/schema.yaml") + ":1:2: not YAML",
				in("site", "site") + ": missing directory",
				"site/settings.json: not found",
				in("../example", "") + ": no translation",
				in("../example", "templates/entry.html") + ":2:3: unexpected EOF",
				"themes/a.json: not the theme",
				"/url: no file",
			},
		},
		{
			what: "problems",
			ctx:  t.Context(),
			err:  problems,
			want: []string{
				missingTitleLine,
				in("site", "theme") + ": no translation",
				in("site", "theme/templates/entry.html") + ":2:3: unexpected EOF",
				in("site", "themes/a.json") + ": not the theme",
				"/url: no file",
			},
		},
		{
			what:  "problems with -theme",
			ctx:   t.Context(),
			theme: "../example",
			err:   problems,
			want: []string{
				missingTitleLine,
				in("../example", "") + ": no translation",
				in("../example", "templates/entry.html") + ":2:3: unexpected EOF",
				in("site", "themes/a.json") + ": not the theme",
				"/url: no file",
			},
		},
		{what: "a problem", ctx: t.Context(), err: missingTitle, want: []string{missingTitleLine}},
		{
			what: "wrapped problems",
			ctx:  t.Context(),
			err:  fmt.Errorf("publishing the media: %w", content.Errors{missingTitle}),
			want: []string{missingTitleLine},
		},
		{
			what: "problems and another error",
			ctx:  t.Context(),
			err:  errors.Join(content.Errors{missingTitle}, errors.New("x")),
			want: []string{missingTitleLine, "whiteroom build: x"},
		},
		{
			what: "joins in a join",
			ctx:  t.Context(),
			err:  errors.Join(errors.Join(errors.New("x"), missingTitle), errors.Join(errors.New("y"))),
			want: []string{"whiteroom build: x", missingTitleLine, "whiteroom build: y"},
		},
		{what: "an error", ctx: t.Context(), err: errors.New("x"), want: []string{"whiteroom build: x"}},
		{what: "interrupted", ctx: canceled, err: context.Canceled, want: []string{"whiteroom build: interrupted"}},
		{
			what: "interrupted, with another error",
			ctx:  canceled,
			err:  errors.Join(context.Canceled, errors.New("x")),
			want: []string{"whiteroom build: interrupted", "whiteroom build: x"},
		},
		{
			what: "another error, after the context is done",
			ctx:  canceled,
			err:  errors.New("x"),
			want: []string{"whiteroom build: x"},
		},
	} {
		var b strings.Builder
		errorPrinter{w: &b, command: "whiteroom build", site: "site", theme: tt.theme, stored: tt.stored}.printError(tt.ctx, tt.err)
		if want := strings.Join(tt.want, "\n") + "\n"; b.String() != want {
			t.Errorf("%s: printed:\n%s\nwant:\n%s", tt.what, b.String(), want)
		}
	}
}

// TestSummary checks the summary of builds, with the plural of the numbers.
func TestSummary(t *testing.T) {
	warnings := func(n int) []*content.Error { return make([]*content.Error, n) }
	for _, tt := range []struct {
		res  build.Result
		want string
	}{
		{
			build.Result{Release: "0123456789abcdef", Changed: true, Pages: 50, Files: 69, Warnings: warnings(5)},
			"published release 0123456789abcdef in out: 50 pages, 69 files, 5 warnings",
		},
		{
			build.Result{Release: "0123456789abcdef", Pages: 2, Files: 3, Warnings: warnings(1)},
			"release 0123456789abcdef in out is already published: 2 pages, 3 files, 1 warning",
		},
		{
			build.Result{Release: "0123456789abcdef", Changed: true, Pages: 1, Files: 1},
			"published release 0123456789abcdef in out: 1 page, 1 file",
		},
	} {
		if got := summary(&tt.res, "out"); got != tt.want {
			t.Errorf("summary(%+v) = %q, want %q", tt.res, got, tt.want)
		}
	}
}

// TestSiteURL checks the URLs that whiteroom serve public prints: with localhost for an unspecified IP, and with the
// bytes of the path of the site URL that URLs cannot have percent-encoded in upper case, and the others as they are.
func TestSiteURL(t *testing.T) {
	for _, tt := range []struct{ addr, base, want string }{
		{"127.0.0.1:8080", "", "http://127.0.0.1:8080/"},
		{"127.0.0.1:41234", "/blog", "http://127.0.0.1:41234/blog/"},
		{"0.0.0.0:8080", "", "http://localhost:8080/"},
		{"[::]:8080", "/blog", "http://localhost:8080/blog/"},
		{"[::1]:8080", "", "http://[::1]:8080/"},
		{"127.0.0.1:8080", "/ブ%20ログ", "http://127.0.0.1:8080/%E3%83%96%20%E3%83%AD%E3%82%B0/"},
		{"127.0.0.1:8080", "/a(b)/it's/%e6", "http://127.0.0.1:8080/a(b)/it's/%e6/"},
		{"127.0.0.1:8080", "/a b\x01\x7f", "http://127.0.0.1:8080/a%20b%01%7F/"},
	} {
		if got := siteURL(tt.addr, tt.base); got != tt.want {
			t.Errorf("siteURL(%q, %q) = %q, want %q", tt.addr, tt.base, got, tt.want)
		}
	}
}

func TestVersion(t *testing.T) {
	code, stdout, stderr := runCmd(t, "version")
	if code != 0 || stderr != "" || !strings.HasPrefix(stdout, "whiteroom devel (commit ") || !strings.HasSuffix(stdout, ")\n") ||
		strings.Count(stdout, "\n") != 1 {
		t.Errorf("whiteroom version = %d, with stdout %q and stderr %q", code, stdout, stderr)
	}
	oldVersion, oldCommit := version, commit
	t.Cleanup(func() { version, commit = oldVersion, oldCommit })
	version, commit = "v1.2.3", "abc123"
	if _, stdout, _ := runCmd(t, "version"); stdout != "whiteroom v1.2.3 (commit abc123)\n" {
		t.Errorf("whiteroom version with -X values = %q", stdout)
	}
	code, stdout, stderr = runCmd(t, "version", "extra")
	if code != 2 || stdout != "" || !strings.Contains(stderr, `unexpected argument "extra"`) {
		t.Errorf("whiteroom version extra = %d, with stdout %q and stderr %q, want 2", code, stdout, stderr)
	}
	code, stdout, stderr = runCmd(t, "version", "-h")
	if code != 0 || stdout != "" || !strings.HasPrefix(stderr, versionUsage) {
		t.Errorf("whiteroom version -h = %d, with stdout %q and stderr %q, want 0 and the usage on stderr", code, stdout, stderr)
	}
	if !strings.Contains(usage, "\n  whiteroom version\n") {
		t.Errorf("the list of the commands has no whiteroom version:\n%s", usage)
	}
}

func TestRevision(t *testing.T) {
	for _, tc := range []struct {
		name     string
		settings []debug.BuildSetting
		want     string
	}{
		{"revision only", []debug.BuildSetting{{Key: "vcs.revision", Value: "abc123"}}, "abc123"},
		{"modified", []debug.BuildSetting{{Key: "vcs.revision", Value: "abc123"}, {Key: "vcs.modified", Value: "true"}}, "abc123-dirty"},
		{"not modified", []debug.BuildSetting{{Key: "vcs.modified", Value: "false"}, {Key: "vcs.revision", Value: "abc123"}}, "abc123"},
		{"nothing", nil, ""},
		{"empty revision, no vcs", []debug.BuildSetting{{Key: "-compiler", Value: "gc"}, {Key: "vcs.revision", Value: ""}}, ""},
		{"modified without revision", []debug.BuildSetting{{Key: "vcs.modified", Value: "true"}}, ""},
	} {
		if got := revision(tc.settings); got != tc.want {
			t.Errorf("%s: revision = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestVersionLineUnknown(t *testing.T) {
	if vcsRevision() != "" {
		t.Skip("the test binary has a revision stamped")
	}
	old := commit
	t.Cleanup(func() { commit = old })
	commit = ""
	if line := versionLine(); !strings.Contains(line, "(commit unknown") {
		t.Errorf("versionLine without a commit and without a revision = %q, want the commit unknown", line)
	}
}
