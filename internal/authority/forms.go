package authority

import (
	"net/http"

	"agent-mandate/internal/form"
	"agent-mandate/internal/mandate"
	"agent-mandate/internal/web"
)

// Offer is one action that a person can give to an agent.
type Offer struct {
	Says    string                `json:"says"` // Says and YouLose are the words of the company
	Changes string                `json:"changes"`
	YouLose string                `json:"you_lose"`
	Fields  map[string]form.Field `json:"fields"`  // what the agent fills in, with the limits of the company
	Rule    mandate.Rule          `json:"rule"`    // the least strict rule that the person can choose
	Meaning string                `json:"meaning"` // goes back in the mandate, to show that the person read this text
}

// handleForms answers GET /forms: what a person can choose from, for each action at each company. An action that the
// company denies is left out.
func (a *Authority) handleForms(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.identify(r); !ok {
		a.refuse(w, http.StatusUnauthorized, "read forms", "", "a valid personal secret is required")
		return
	}
	offers := map[string]map[string]Offer{}
	for company, f := range a.Forms {
		offers[company] = map[string]Offer{}
		for name, action := range f.Actions {
			if rule := a.offered(company, name); rule != "" {
				offers[company][name] = Offer{action.Says, action.Changes, action.YouLose, action.Fields, rule, a.Forms.Meaning(company, name)}
			}
		}
	}
	web.WriteJSON(w, http.StatusOK, offers)
}
