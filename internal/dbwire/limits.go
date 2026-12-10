package dbwire

// MaxKey is the largest key of the engine, in bytes.
const MaxKey = 4096

// MaxCommitOps is the most ops of a Commit: the limit of bytes counts them as they are sent, and a Commit of very many
// tiny ops would cost the daemon many times its bytes in memory.
const MaxCommitOps = 1 << 22

// HelloFrame is the largest payload of a frame, on either end, until the reply to a Hello has told the daemon's own.
const HelloFrame = 1 << 20

// A window is the reads (Get, Scan, Object) that a client sends on a connection before it reads their replies: at most
// WindowRequests requests of at most WindowBytes bytes together as they are sent. WindowBytes is the size of the buffer
// that a Reader reads its stream into, so the daemon takes a window with one read, whatever the buffers of the
// connection are.
const (
	ReadBuffer     = 32 << 10
	WindowRequests = 256
	WindowBytes    = ReadBuffer
)
