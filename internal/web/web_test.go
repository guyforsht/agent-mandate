package web

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestHandleHello(t *testing.T) {
	req := httptest.NewRequest("GET", "/hello", nil)
	rec := httptest.NewRecorder()

	HandleHello(rec, req)

	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusOK)
	}
	if got, want := rec.Body.String(), "hello\n"; got != want {
		t.Errorf("body = %q, want %q", got, want)
	}
}

func TestParseAddresses(t *testing.T) {
	got, err := ParseAddresses(`{"company-a":"http://company-a:8080"}`)
	if err != nil || got["company-a"] != "http://company-a:8080" {
		t.Errorf("got %v, %v", got, err)
	}
	if got, err := ParseAddresses(""); err != nil || len(got) != 0 {
		t.Errorf("empty text: got %v, %v", got, err)
	}
	for _, bad := range []string{`hello`, `{"company-a":""}`, `{"company-a":"company-a:8080"}`, `{"company-a":"file:///etc"}`} {
		if _, err := ParseAddresses(bad); err == nil {
			t.Errorf("ParseAddresses(%s) accepted a bad value", bad)
		}
	}
}

func TestLimitRecovers(t *testing.T) {
	l := &limiter{senders: map[string]*sender{}}
	now := time.Now()
	for range LimitBurst {
		if ok, _ := l.allow("a", now); !ok {
			t.Fatal("limited too early")
		}
	}
	if ok, report := l.allow("a", now); ok || !report {
		t.Error("want a limit that is reported")
	}
	if ok, report := l.allow("a", now); ok || report {
		t.Error("want a limit that is not reported again")
	}
	if ok, _ := l.allow("a", now.Add(time.Second)); !ok {
		t.Error("still limited after a second")
	}
	for i := range maxSenders {
		l.allow(fmt.Sprint(i), now)
	}
	l.allow("new", now.Add(time.Hour))
	if len(l.senders) != 1 {
		t.Errorf("%d senders are remembered, want only the new one", len(l.senders))
	}
}

func TestSlowHeaderIsClosed(t *testing.T) {
	server := NewServer("", http.NotFoundHandler())
	if server.ReadTimeout == 0 || server.WriteTimeout == 0 || server.IdleTimeout == 0 {
		t.Error("a time limit is missing")
	}
	server.ReadHeaderTimeout = 100 * time.Millisecond // do not wait 5 seconds in a test
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go server.Serve(listener)
	defer server.Close()
	conn, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprint(conn, "POST /verify HTTP/1.1\r\n") // and nothing more
	conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	if _, err := io.ReadAll(bufio.NewReader(conn)); err != nil {
		t.Errorf("the broker still waits: %v", err)
	}
}
