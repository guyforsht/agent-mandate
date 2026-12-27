package web

import (
	"net"
	"net/http"
	"sync"
	"time"
)

const (
	LimitBurst     = 60 // how many requests one sender can make at once
	limitPerSecond = 2  // and after that
	maxSenders     = 1000
)

// limiter counts requests for each sender, so that one agent cannot fill the log or keep the program
// busy. A sender is an IP address: a mandate is no use here, because anyone can send bad ones.
type limiter struct {
	mu      sync.Mutex
	senders map[string]*sender
}

type sender struct {
	left     float64 // requests that it may still make now
	seen     time.Time
	reported time.Time // when the log last said that this sender is limited
}

// allow reports whether this request may continue. If not, report says whether to write it in the
// log: once a minute for each sender, because the log is what we protect.
func (l *limiter) allow(address string, now time.Time) (ok, report bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.senders[address]
	if s == nil {
		if len(l.senders) >= maxSenders {
			l.forget(now)
		}
		s = &sender{left: LimitBurst, seen: now}
		l.senders[address] = s
	}
	s.left = min(LimitBurst, s.left+now.Sub(s.seen).Seconds()*limitPerSecond)
	s.seen = now
	if s.left >= 1 {
		s.left--
		return true, false
	}
	if now.Sub(s.reported) < time.Minute {
		return false, false
	}
	s.reported = now
	return false, true
}

// forget removes senders that were quiet long enough to have all their requests back.
func (l *limiter) forget(now time.Time) {
	for address, s := range l.senders {
		if now.Sub(s.seen).Seconds()*limitPerSecond >= LimitBurst {
			delete(l.senders, address)
		}
	}
}

// Limited puts the limit in front of every address of a program. The function free says which requests are
// never limited, and report writes a line in the log about a sender that is.
func Limited(next http.Handler, free func(*http.Request) bool, report func(reason string)) http.Handler {
	l := &limiter{senders: map[string]*sender{}}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if free(r) {
			next.ServeHTTP(w, r)
			return
		}
		address, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			address = r.RemoteAddr
		}
		ok, tell := l.allow(address, time.Now())
		if ok {
			next.ServeHTTP(w, r)
			return
		}
		if tell {
			report("too many requests from " + address)
		}
		WriteError(w, http.StatusTooManyRequests, "too many requests")
	})
}
