package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"agent-mandate/internal/web"
)

// These tests come from the second round of attacks, see attempt 8 in docs/findings.md.

const readPath = "/companies/company-a/actions/read_claim"

func TestExtraDetailsAreDenied(t *testing.T) {
	const good = `{"address":"5 New Street"}`
	tests := []struct {
		name, path, body string
		status           int
	}{
		{"address", addressPath, good, 200},
		{"no details", readPath, "", 200},
		{"empty details", readPath, " {} ", 200},
		{"hidden cancel in an address", addressPath, `{"address":"5 New Street","policy":"cancelled"}`, 400},
		{"second address in capitals", addressPath, `{"address":"5 New Street","ADDRESS":"9 Thief Road"}`, 400},
		{"only capitals", addressPath, `{"Address":"5 New Street"}`, 400},
		{"address is a list", addressPath, `{"address":["5 New Street"]}`, 400},
		{"empty address", addressPath, `{"address":" "}`, 400},
		{"no address", addressPath, "", 400},
		{"not an object", addressPath, `["address"]`, 400},
		{"null", addressPath, `null`, 400},
		{"details for reading", readPath, `{"policy":"cancelled"}`, 400},
		{"details for cancelling", cancelPath, `{"company":"company-b"}`, 400},
		{"null for reading", readPath, `null`, 400},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b, company, logged, _, token := newAskingBroker(t)
			b.policy = allowAll
			rec := post(b, tt.path, "Bearer "+token, tt.body)
			sent, result := 1, `"result":"allow"`
			if tt.status != 200 {
				sent, result = 0, `"result":"deny"`
			}
			if rec.Code != tt.status || len(company.paths) != sent {
				t.Errorf("got %d %s and %d sent, want %d and %d", rec.Code, rec.Body, len(company.paths), tt.status, sent)
			}
			if strings.Count(logged.String(), "\n") != 1 || !strings.Contains(logged.String(), result) {
				t.Errorf("want one log line with %s, got %s", result, logged)
			}
		})
	}
}

// A body that is too large was logged as "allow", although nothing was sent.
func TestLargeBodyIsLoggedAsDeny(t *testing.T) {
	b, company, logged, _, token := newAskingBroker(t)
	wantAnswer(t, post(b, readPath, "Bearer "+token, strings.Repeat(" ", web.MaxBodySize+1)), 400, "cannot read")
	if len(company.paths) != 0 || strings.Contains(logged.String(), `"result":"allow"`) {
		t.Errorf("%d sent, log: %s", len(company.paths), logged)
	}
}

// The agent starts a request, dana revokes, and only then the agent sends the rest.
func TestRevokedWhileTheBodyArrives(t *testing.T) {
	b, company, _, id, token := newAskingBroker(t)
	body, agent := io.Pipe()
	req := newAgentRequest(readPath, "Bearer "+token, "{}")
	req.Body = body // the same text, but slowly
	rec := httptest.NewRecorder()
	done := make(chan bool)
	go func() { b.routes().ServeHTTP(rec, req); close(done) }()

	fmt.Fprint(agent, "{") // returns when the broker has read it
	if err := b.home.DB.Revoke("dana", id); err != nil {
		t.Fatal(err)
	}
	fmt.Fprint(agent, "}")
	agent.Close()
	<-done
	wantAnswer(t, rec, 403, "mandate revoked")
	if len(company.paths) != 0 {
		t.Error("the request reached the company after the revoke")
	}
}

// 30 answers at the same moment carry out the action once.
func TestApprovalsTogether(t *testing.T) {
	b, company, _, _, token := newAskingBroker(t)
	id := ask(t, b, token, cancelPath, "")
	var wg sync.WaitGroup
	codes := make(chan int, 30)
	for range cap(codes) {
		wg.Go(func() { codes <- post(b, "/approvals/"+id+"/approve", "Bearer "+danaSecret, "").Code })
	}
	wg.Wait()
	close(codes)
	done := 0
	for code := range codes {
		if code == 200 {
			done++
		} else if code != 404 {
			t.Errorf("status %d", code)
		}
	}
	if done != 1 || len(company.paths) != 1 {
		t.Errorf("%d approvals accepted, %d requests sent, want 1 and 1", done, len(company.paths))
	}
}

// A company answers with a number that is not a status. It has the request, so the log must say so.
func TestCompanyAnswersNonsense(t *testing.T) {
	b, _, logged, _, token := newAskingBroker(t)
	b.companies["company-a"] = startCompany(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, _, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		fmt.Fprint(conn, "HTTP/1.1 099 Odd\r\nContent-Length: 0\r\nConnection: close\r\n\r\n")
		conn.Close()
	}))
	id := ask(t, b, token, cancelPath, "")
	defer func() {
		if p := recover(); p != nil {
			t.Errorf("the broker stopped in the middle: %v", p)
		}
	}()
	wantAnswer(t, post(b, "/approvals/"+id+"/approve", "Bearer "+danaSecret, ""), 502, "not known what happened")
	if !strings.Contains(logged.String(), `"msg":"sent"`) || !strings.Contains(logged.String(), `"result":"unknown"`) {
		t.Errorf("the log does not say what happened: %s", logged)
	}
}

func TestLimit(t *testing.T) {
	b, _, _, id, _ := newAskingBroker(t)
	var logged logBuffer
	b.logTo(&logged)
	forAgents, forPeople := b.limited(), b.home.PeopleHandler()
	send := func(path, authorization, address string) int {
		req := httptest.NewRequest("POST", path, nil)
		req.Header.Set("Authorization", authorization)
		req.RemoteAddr = address
		rec := httptest.NewRecorder()
		if strings.HasPrefix(path, "/mandates") {
			forPeople.ServeHTTP(rec, req)
		} else {
			forAgents.ServeHTTP(rec, req)
		}
		return rec.Code
	}
	const agent = "10.0.0.1:5000"
	for range 1000 {
		send(readPath, "Bearer nonsense", agent)
	}
	if got := send(readPath, "Bearer nonsense", "10.0.0.1:6000"); got != 429 {
		t.Errorf("another port of the same sender: %d, want 429", got)
	}
	if lines := strings.Count(logged.String(), "\n"); lines > web.LimitBurst+20 {
		t.Errorf("the requests wrote %d lines in the log", lines)
	}
	if strings.Count(logged.String(), "too many requests from 10.0.0.1") != 1 {
		t.Error("want one line that says who was limited")
	}
	if got := send(readPath, "Bearer nonsense", "10.0.0.2:5000"); got != 403 {
		t.Errorf("another sender: %d, want 403", got)
	}
	for range 1000 {
		send("/mandates/"+id+"/revoke", "Bearer nonsense", agent)
	}
	if got := send("/mandates/"+id+"/revoke", "Bearer nonsense", agent); got != 429 {
		t.Errorf("wrong secrets at the authority: %d, want 429", got)
	}
	// Dana may have the same address as the agent, and must still be able to stop it.
	if got := send("/mandates/"+id+"/revoke", "Bearer "+danaSecret, agent); got != 200 {
		t.Errorf("dana revokes: %d, want 200", got)
	}
}
