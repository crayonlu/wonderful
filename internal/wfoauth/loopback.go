package wfoauth

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"time"
)

// loopback receives the authorization code on 127.0.0.1 (RFC 8252 §7.3). It
// only ever listens on the loopback interface, and it verifies `state` before
// accepting a code.
type loopback struct {
	srv      *http.Server
	Redirect string
	code     chan string
	failure  chan string
}

func startLoopback(port int, wantState string) (*loopback, error) {
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return nil, failure("loopback listener", err)
	}
	lb := &loopback{
		Redirect: fmt.Sprintf("http://127.0.0.1:%d/callback", ln.Addr().(*net.TCPAddr).Port),
		code:     make(chan string, 1),
		failure:  make(chan string, 1),
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if e := q.Get("error"); e != "" {
			select {
			case lb.failure <- e:
			default:
			}
			http.Error(w, "authorization failed: "+e, http.StatusBadRequest)
			return
		}
		if q.Get("state") != wantState {
			select {
			case lb.failure <- "state_mismatch":
			default:
			}
			http.Error(w, "state mismatch", http.StatusBadRequest)
			return
		}
		select {
		case lb.code <- q.Get("code"):
		default:
		}
		_, _ = w.Write([]byte("Authorization complete. You can close this window."))
	})
	lb.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = lb.srv.Serve(ln) }()
	return lb, nil
}

// wait blocks for the code, an explicit failure, or ctx.
func (lb *loopback) wait(ctx context.Context) (string, error) {
	select {
	case c := <-lb.code:
		return c, nil
	case e := <-lb.failure:
		return "", failure("authorization rejected: "+e, nil)
	case <-ctx.Done():
		return "", failure("authorization timed out", ctx.Err())
	}
}

func (lb *loopback) close() {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_ = lb.srv.Shutdown(ctx)
}
