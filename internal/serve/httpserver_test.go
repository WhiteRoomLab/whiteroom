package serve

import (
	"io"
	"log"
	"net/http"
	"testing"
	"time"
)

func TestNewHTTPServer(t *testing.T) {
	h := http.NewServeMux()
	logger := log.New(io.Discard, "", 0)
	srv := NewHTTPServer(h, logger)
	if srv.Handler != http.Handler(h) {
		t.Error("the Handler is not the one that NewHTTPServer was given")
	}
	for _, tt := range []struct {
		name      string
		got, want time.Duration
	}{
		{"ReadHeaderTimeout", srv.ReadHeaderTimeout, 10 * time.Second},
		{"ReadTimeout", srv.ReadTimeout, 30 * time.Second},
		{"WriteTimeout", srv.WriteTimeout, 0},
		{"IdleTimeout", srv.IdleTimeout, 120 * time.Second},
	} {
		if tt.got != tt.want {
			t.Errorf("%s = %v, want %v", tt.name, tt.got, tt.want)
		}
	}
	if srv.MaxHeaderBytes != 0 {
		t.Errorf("MaxHeaderBytes = %d, want 0", srv.MaxHeaderBytes)
	}
	if srv.DisableGeneralOptionsHandler {
		t.Error("DisableGeneralOptionsHandler is true, want the default")
	}
	if srv.ConnContext != nil {
		t.Error("the server has a ConnContext")
	}
	if srv.ErrorLog != logger {
		t.Error("the ErrorLog is not the one that NewHTTPServer was given")
	}
	if srv.TLSConfig != nil || srv.Addr != "" {
		t.Error("the server has an Addr or a TLSConfig, which its caller gives")
	}

	if got := NewHTTPServer(h, nil).ErrorLog; got == nil || got.Writer() != io.Discard {
		t.Errorf("the ErrorLog of NewHTTPServer(h, nil) is %v, want one that discards", got)
	}
	if a, b := NewHTTPServer(h, nil), NewHTTPServer(h, nil); a == b {
		t.Error("NewHTTPServer returns the same server twice")
	}
}
