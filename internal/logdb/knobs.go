package logdb

// testKnobSet is the values that only tests change; forbidigo keeps testKnobs and the fields to this file's functions.
type testKnobSet struct {
	// format is 0, or the version that a test has made this program's own.
	format uint32
	// maxBody bounds the body of a record.
	maxBody int
	// baseBytes is about the size of the ops of a base record; an op that is larger goes alone.
	baseBytes int
	// coreOpsStart is how many descriptors of ops a decision of the core makes room for at first, and coreOpsMax is
	// the most that the room grows to (at least twice, for a record that has more); the ops of a record that has more
	// are read by the cursor.
	coreOpsStart, coreOpsMax int
}

var testKnobs = testKnobSet{maxBody: 1 << 28, baseBytes: 4 << 20, coreOpsStart: 256, coreOpsMax: 1 << 16}

// SetFormatVersion makes v the version of this program, which writes it and reads it and the one before, until restore
// is called. It is for the tests of other packages, which forbidigo keeps it to: they must not run in parallel with a
// test that opens a store, and must call restore after every store that they have opened is closed.
//
//nolint:forbidigo // the one place that writes testKnobs.format: tests call it
func SetFormatVersion(v uint32) (restore func()) {
	old := testKnobs.format
	testKnobs.format = v
	return func() { testKnobs.format = old }
}

// currentVersion is the version that this program writes, and reads with the one before it.
func currentVersion() uint32 {
	if v := testKnobs.format; v != 0 { //nolint:forbidigo // the one place that reads it: tests set it
		return v
	}
	return formatVersion
}

func maxBody() int {
	return testKnobs.maxBody //nolint:forbidigo // the one place that reads it: tests lower it
}

func baseBytes() int {
	return testKnobs.baseBytes //nolint:forbidigo // the one place that reads it: tests lower it
}

func coreOpsStart() int {
	return testKnobs.coreOpsStart //nolint:forbidigo // the one place that reads it: tests lower it
}

func coreOpsMax() int {
	return testKnobs.coreOpsMax //nolint:forbidigo // the one place that reads it: tests lower it
}
