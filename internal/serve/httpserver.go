package serve

import (
	"io"
	"log"
	"net/http"
	"time"
)

// NewHTTPServer returns an http.Server for h with the limits of the built-in public server. errorLog gets the errors
// of net/http itself; nil discards them.
func NewHTTPServer(h http.Handler, errorLog *log.Logger) *http.Server {
	if errorLog == nil {
		errorLog = log.New(io.Discard, "", 0)
	}
	// ReadTimeout also ends requests whose bodies, which the server never needs, do not come. No WriteTimeout, which
	// would cut the downloads of large files on slow connections.
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		IdleTimeout:       120 * time.Second,
		ErrorLog:          errorLog,
	}
}
