package mandate

import (
	"crypto/ed25519"
	"errors"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"agent-mandate/internal/proof"
)

// fakeMemory holds what was revoked and which proofs were used, and can act like a broken store.
type fakeMemory struct {
	revoked                     map[[2]string]bool // person and mandate id
	used                        map[[2]string]bool // mandate id and proof id
	revokesBroken, proofsBroken bool
}

func (f *fakeMemory) IsRevoked(person, id string) (bool, error) {
	if f.revokesBroken {
		return false, errors.New("store is down")
	}
	return f.revoked[[2]string{person, id}], nil
}

func (f *fakeMemory) UseProof(mandateID, proofID string, _ time.Time) (bool, error) {
	if f.proofsBroken {
		return false, errors.New("store is down")
	}
	id := [2]string{mandateID, proofID}
	first := !f.used[id]
	if f.used == nil {
		f.used = map[[2]string]bool{}
	}
	f.used[id] = true
	return first, nil
}

func TestCheck(t *testing.T) {
	publicKey, privateKey := newKeys(t)
	_, strangerKey := newKeys(t)
	agentPublic, agentKey := newKeys(t)

	active := Mandate{
		ID:        "m-active",
		Person:    "dana",
		Agent:     "agent-1",
		AgentKey:  agentPublic,
		Companies: Companies{"company-a": {"read_claim": {Allow, "m", nil, nil}}, "company-b": {"read_claim": {Allow, "m", nil, nil}}},
		ExpiresAt: time.Now().Add(time.Hour),
	}
	revoked := active
	revoked.ID = "m-revoked"
	expired := active
	expired.ID = "m-expired"
	expired.ExpiresAt = time.Now().Add(-time.Hour)
	// A mandate from before there were agent keys, and one with a key of a kind we do not know.
	old, strange := active.toClaims(), active.toClaims()
	old.Confirm = nil
	strange.Confirm = &confirmation{agentJWK{Type: "RSA", X: FormatAgentKey(agentPublic)}}

	// A mandate from before each company had its own actions. Its fields must not count.
	oldActions := jwt.MapClaims{"agent": "agent-1", "sub": "dana", "jti": active.ID, "aud": []string{"company-a"},
		"actions": []string{"read_claim"}, "cnf": active.toClaims().Confirm, "exp": active.ExpiresAt.Unix()}
	oldActionsToken := signType(t, tokenType, jwt.SigningMethodEdDSA, oldActions, privateKey)

	activeToken := signWith(t, jwt.SigningMethodEdDSA, active.toClaims(), privateKey)
	revokedToken := signWith(t, jwt.SigningMethodEdDSA, revoked.toClaims(), privateKey)
	expiredToken := signWith(t, jwt.SigningMethodEdDSA, expired.toClaims(), privateKey)
	strangerToken := signWith(t, jwt.SigningMethodEdDSA, active.toClaims(), strangerKey)
	expiredStrangerToken := signWith(t, jwt.SigningMethodEdDSA, expired.toClaims(), strangerKey)
	oldToken := signWith(t, jwt.SigningMethodEdDSA, old, privateKey)
	strangeToken := signWith(t, jwt.SigningMethodEdDSA, strange, privateKey)

	memory := &fakeMemory{revoked: map[[2]string]bool{
		{"dana", revoked.ID}: true,
		{"yossi", active.ID}: true, // not yossi's mandate, so it must keep working
	}}

	tests := []struct {
		name            string
		token           string
		signer          ed25519.PrivateKey // nil: no proof at all
		memory          Memory
		company, action string
		wantID          string // empty when the token could not be trusted
		want            Decision
	}{
		{"allowed", activeToken, agentKey, memory, "company-a", "read_claim", active.ID, Decision{true, false, "allowed"}},
		{"stolen, no proof", activeToken, nil, memory, "company-a", "read_claim", active.ID, Decision{false, false, "the request is not signed by the agent's key"}},
		{"stolen, signed with the key of the thief", activeToken, strangerKey, memory, "company-a", "read_claim", active.ID, Decision{false, false, "the request is not signed by the agent's key"}},
		{"mandate without an agent key", oldToken, agentKey, memory, "company-a", "read_claim", active.ID, Decision{false, false, "mandate has no agent key"}},
		{"mandate with one list of actions", oldActionsToken, agentKey, memory, "company-a", "read_claim", active.ID, Decision{false, false, "company not allowed"}},
		{"agent key of another kind", strangeToken, agentKey, memory, "company-a", "read_claim", active.ID, Decision{false, false, "mandate has no agent key"}},
		{"cannot save the proof", activeToken, agentKey, &fakeMemory{proofsBroken: true}, "company-a", "read_claim", active.ID, Decision{false, false, "cannot check whether the proof was used"}},
		{"revoked at first company", revokedToken, agentKey, memory, "company-a", "read_claim", revoked.ID, Decision{false, false, "mandate revoked"}},
		{"revoked at second company", revokedToken, agentKey, memory, "company-b", "read_claim", revoked.ID, Decision{false, false, "mandate revoked"}},
		{"cannot check revocation", activeToken, agentKey, &fakeMemory{revokesBroken: true}, "company-a", "read_claim", active.ID, Decision{false, false, "cannot check revocation"}},
		{"expired", expiredToken, agentKey, memory, "company-a", "read_claim", expired.ID, Decision{false, false, "mandate expired"}},
		// Anyone could have written this id, so it must not get into the log.
		{"expired with a wrong signing key", expiredStrangerToken, agentKey, memory, "company-a", "read_claim", "", Decision{false, false, "mandate is not valid"}},
		{"changed payload", changeAction(t, activeToken), agentKey, memory, "company-a", "cancel_policy", "", Decision{false, false, "mandate is not valid"}},
		{"wrong signing key", strangerToken, agentKey, memory, "company-a", "read_claim", "", Decision{false, false, "mandate is not valid"}},
		{"wrong company", activeToken, agentKey, memory, "company-c", "read_claim", active.ID, Decision{false, false, "company not allowed"}},
		{"action not allowed", activeToken, agentKey, memory, "company-a", "cancel_policy", active.ID, Decision{false, false, "action not allowed"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := newRequest(t, tt.token, tt.signer, tt.company, tt.action)
			m, got := Check(r, publicKey, tt.memory)
			if got != tt.want {
				t.Errorf("decision = %+v, want %+v", got, tt.want)
			}
			if m.ID != tt.wantID {
				t.Errorf("mandate id = %q, want %q", m.ID, tt.wantID)
			}
		})
	}

	// Someone who read a whole request on the way sends it again.
	r := newRequest(t, activeToken, agentKey, "company-a", "read_claim")
	if _, got := Check(r, publicKey, memory); !got.Allowed {
		t.Fatalf("first time: %+v", got)
	}
	if _, got := Check(r, publicKey, memory); got.Allowed || got.Reason != "the proof was already used" {
		t.Errorf("second time: %+v", got)
	}
}

func newRequest(t *testing.T, token string, signer ed25519.PrivateKey, company, action string) Request {
	t.Helper()
	signed := proof.Request{Method: "POST", URI: "/companies/" + company + "/actions/" + action, Mandate: token}
	r := Request{Request: signed, Company: company, Action: action, Meaning: "m"}
	if signer != nil {
		var err error
		if r.Proof, err = proof.Sign(signed, signer, time.Now()); err != nil {
			t.Fatal(err)
		}
	}
	return r
}
