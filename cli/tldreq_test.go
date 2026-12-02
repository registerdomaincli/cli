package cli

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/registerdomaincli/cli/apitypes"
)

// requirementsFake wires a fake server answering /v1/tlds/{tld}/requirements
// plus the quote/order endpoints a register flow touches. The captured order
// lets tests assert on the wire contract.
func requirementsFake(t *testing.T, req apitypes.TldRequirements, gotOrder *apitypes.CreateOrderRequest) (serverURL string) {
	t.Helper()
	s := fakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/tlds/cat/requirements":
			_ = json.NewEncoder(w).Encode(req)
		case r.URL.Path == "/v1/quote":
			_ = json.NewEncoder(w).Encode(apitypes.Quote{
				Domain: "acme.cat", Years: 1, Kind: "registration",
				NetCents: 3000, TaxCents: 630, TotalCents: 3630, Currency: "eur",
			})
		case r.URL.Path == "/v1/orders":
			_ = json.NewDecoder(r.Body).Decode(gotOrder)
			_ = json.NewEncoder(w).Encode(apitypes.Order{
				ID: "ordcat", Kind: "registration", Domain: "acme.cat",
				NetCents: 3000, TaxCents: 630, TotalCents: 3630, Currency: "eur",
				Status: "pending_payment", CheckoutURL: "https://checkout.example/pay",
			})
		case r.URL.Path == "/v1/contact-sets" || r.URL.Path == "/v1/me":
			_ = json.NewEncoder(w).Encode(apitypes.ContactSetsResponse{})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	})
	return s.URL
}

// registerCatArgs is the minimal registrant flag set for a .cat register.
func registerCatArgs(extra ...string) []string {
	args := []string{
		"register", "acme.cat", "--years", "1",
		"--first-name", "T", "--last-name", "U", "--email", "t@u.io",
		"--phone", "+34000000000", "--address1", "X", "--city", "Y",
		"--zip", "Z", "--country", "ES",
	}
	return append(args, extra...)
}

// TestRegisterTLDCarriesRequirements asserts .cat's intake answers ride the
// order body: acknowledgement fields echo their fixed value with --yes, and
// the --req answers pass verbatim.
func TestRegisterTLDCarriesRequirements(t *testing.T) {
	setConfigDir(t)
	setLocale(t, "en")
	t.Setenv("SSH_CONNECTION", "1")

	var gotOrder apitypes.CreateOrderRequest
	url := requirementsFake(t, apitypes.TldRequirements{
		TLD: "cat",
		Fields: []apitypes.TldRequirementField{
			{Name: "intended-use", Type: "string", Required: true, Description: "Intended use"},
			{Name: "agreement", Type: "acknowledgement", Value: "yes", Label: "I agree"},
		},
		Notices: []string{"The .cat registry requires an intended use."},
	}, &gotOrder)

	runRoot(t, append([]string{
		"--server", url, "--token", "dcl_x", "--json",
	}, registerCatArgs(
		"--yes", "--no-wait",
		"--req", "intended-use=personal blog in Catalan",
	)...), "")

	if gotOrder.TLDRequirements["intended-use"] != "personal blog in Catalan" {
		t.Errorf("order tldRequirements.intended-use = %q", gotOrder.TLDRequirements["intended-use"])
	}
	if gotOrder.TLDRequirements["agreement"] != "yes" {
		t.Errorf("acknowledgement must echo the fixed value, got %q", gotOrder.TLDRequirements["agreement"])
	}
}

// TestRegisterTLDAgentSkipsPreflight asserts the agent shortcut: without
// --req on a non-TTY stdin, register never calls the requirements endpoint
// and sends no tldRequirements — the server's order-time validation is the
// authoritative gate.
func TestRegisterTLDAgentSkipsPreflight(t *testing.T) {
	setConfigDir(t)
	setLocale(t, "en")

	var ord apitypes.CreateOrderRequest
	calls := 0
	s := fakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/v1/tlds/cat/requirements":
			calls++
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(apitypes.APIError{Error: "not found", Code: "not_found"})
		case r.URL.Path == "/v1/quote":
			_ = json.NewEncoder(w).Encode(apitypes.Quote{
				Domain: "acme.cat", Years: 1, Kind: "registration",
				NetCents: 3000, TaxCents: 630, TotalCents: 3630, Currency: "eur",
			})
		case r.URL.Path == "/v1/orders":
			_ = json.NewDecoder(r.Body).Decode(&ord)
			_ = json.NewEncoder(w).Encode(apitypes.Order{
				ID: "ordcat", Kind: "registration", Domain: "acme.cat",
				Status: "pending_payment", CheckoutURL: "https://checkout.example/pay",
			})
		case r.URL.Path == "/v1/contact-sets" || r.URL.Path == "/v1/me":
			_ = json.NewEncoder(w).Encode(apitypes.ContactSetsResponse{})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	})
	runRoot(t, append([]string{"--server", s.URL, "--token", "dcl_x"}, registerCatArgs("--yes", "--no-wait")...), "")

	if calls != 0 {
		t.Errorf("agent register must not call the requirements endpoint, got %d calls", calls)
	}
	if len(ord.TLDRequirements) != 0 {
		t.Errorf("agent register without --req must send no answers: %+v", ord.TLDRequirements)
	}
}

// TestRegisterTLDNonInteractiveMissingRequirements asserts the interactive
// path: on a TTY stdin the preflight runs and a required field without an
// answer fails naming the flag BEFORE the order is created.
func TestRegisterTLDNonInteractiveMissingRequirements(t *testing.T) {
	setConfigDir(t)
	setLocale(t, "en")

	var gotOrder apitypes.CreateOrderRequest
	url := requirementsFake(t, apitypes.TldRequirements{
		TLD: "cat",
		Fields: []apitypes.TldRequirementField{
			{Name: "intended-use", Type: "string", Required: true, Description: "Intended use"},
		},
	}, &gotOrder)

	// Force the preflight: pass one --req so len(flags) > 0, leaving the
	// required field unanswered.
	out := runRootErr(t, append([]string{
		"--server", url, "--token", "dcl_x",
	}, registerCatArgs("--yes", "--no-wait", "--req", "agreement=yes")...))

	if !contains(out, "--req intended-use") {
		t.Errorf("error must name the missing --req flag, got:\n%s", out)
	}
	if gotOrder.Domain != "" {
		t.Errorf("no order must be created when requirements are missing: %+v", gotOrder)
	}
}

// TestRequirementsCommandRendersFields asserts `requirements cat` renders
// the intake fields and their --req names.
func TestRequirementsCommandRendersFields(t *testing.T) {
	setConfigDir(t)
	setLocale(t, "en")

	var unused apitypes.CreateOrderRequest
	url := requirementsFake(t, apitypes.TldRequirements{
		TLD: "cat",
		Fields: []apitypes.TldRequirementField{
			{Name: "intended-use", Type: "string", Required: true, Description: "Intended use of the domain"},
		},
		Notices: []string{"Notice text"},
	}, &unused)

	out := runRoot(t, []string{"--server", url, "--token", "dcl_x", "requirements", "cat"}, "")
	if !contains(out, "intended-use") || !contains(out, "required") || !contains(out, "Notice text") {
		t.Errorf("requirements output missing fields, got:\n%s", out)
	}
}

func contains(s, sub string) bool {
	return strings.Contains(s, sub)
}
