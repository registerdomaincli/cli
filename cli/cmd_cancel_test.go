package cli

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/registerdomaincli/cli/apitypes"
)


// TestCancelRegistrationShowsReceiptAndRefundsWithYes proves the happy path:
// the eligibility reply is shown as a receipt, --yes answers the gate, and
// the POST reaches the server with no body. The order id comes back inside
// the refund acknowledgement.
func TestCancelRegistrationShowsReceiptAndRefundsWithYes(t *testing.T) {
	setConfigDir(t)
	setLocale(t, "en")
	var posted atomic.Bool
	s := fakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/domains/acme.com/cancel-registration":
			_ = json.NewEncoder(w).Encode(apitypes.CancelRegistrationEligibility{
				Domain: "acme.com", Eligible: true,
				OrderID: "550e8400-e29b-41d4-a716-446655440000", TotalCents: 2150, Currency: "eur",
			})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/domains/acme.com/cancel-registration":
			posted.Store(true)
			_ = json.NewEncoder(w).Encode(apitypes.CancelRegistrationResponse{OrderID: "550e8400-e29b-41d4-a716-446655440000", Status: "refunded"})
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	var out bytes.Buffer
	root := NewRootCmd("test")
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetIn(strings.NewReader(""))
	root.SetArgs([]string{"--server", s.URL, "--token", "dcl_x", "--yes", "domains", "cancel-registration", "acme.com"})
	if err := root.Execute(); err != nil {
		t.Fatalf("execute: %v\noutput:\n%s", err, out.String())
	}
	if !posted.Load() {
		t.Error("cancel POST never reached the server")
	}
	o := out.String()
	for _, want := range []string{"21.50", "DELETES acme.com", "refunded"} {
		if !strings.Contains(o, want) {
			t.Errorf("output missing %q:\n%s", want, o)
		}
	}
}

// TestCancelRegistrationFailsWithoutYesOnIneligibleDomain proves the
// no-second-trip rule: when the server answers Eligible=false the command
// fails stating the localized reason and the destructive POST is never sent.
func TestCancelRegistrationFailsWithoutYesOnIneligibleDomain(t *testing.T) {
	setConfigDir(t)
	setLocale(t, "en")
	var posted atomic.Bool
	s := fakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/domains/acme.com/cancel-registration":
			_ = json.NewEncoder(w).Encode(apitypes.CancelRegistrationEligibility{
				Domain: "acme.com", Eligible: false, Reason: "outside_agp",
			})
		case r.Method == http.MethodPost:
			posted.Store(true)
			w.WriteHeader(http.StatusOK)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	var out bytes.Buffer
	root := NewRootCmd("test")
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetIn(strings.NewReader(""))
	root.SetArgs([]string{"--server", s.URL, "--token", "dcl_x", "--yes", "domains", "cancel-registration", "acme.com"})
	err := root.Execute()
	if err == nil {
		t.Fatal("expected the ineligible-domain failure")
	}
	if posted.Load() {
		t.Error("cancellation POST ran for an ineligible domain")
	}
	if !strings.Contains(out.String(), "grace period") {
		t.Errorf("error must name the reason:\n%s", out.String())
	}
}

// TestCancelRegistrationRequiresYesInNonInteractive proves the destructive
// gate: without --yes on a non-TTY stdin the command fails naming the flag
// and the POST is never sent — the eligibility read is not by itself consent
// to delete the domain.
func TestCancelRegistrationRequiresYesInNonInteractive(t *testing.T) {
	setConfigDir(t)
	setLocale(t, "en")
	var posted atomic.Bool
	s := fakeServer(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/v1/domains/acme.com/cancel-registration":
			_ = json.NewEncoder(w).Encode(apitypes.CancelRegistrationEligibility{
				Domain: "acme.com", Eligible: true, OrderID: "o1", TotalCents: 2150, Currency: "eur",
			})
		case r.Method == http.MethodPost:
			posted.Store(true)
			w.WriteHeader(http.StatusOK)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	var out bytes.Buffer
	root := NewRootCmd("test")
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetIn(strings.NewReader("")) // pipe, not a TTY
	root.SetArgs([]string{"--server", s.URL, "--token", "dcl_x", "domains", "cancel-registration", "acme.com"})
	err := root.Execute()
	if err == nil {
		t.Fatal("expected --yes error")
	}
	if posted.Load() {
		t.Error("cancellation POST ran without --yes")
	}
	if !strings.Contains(out.String(), "--yes") {
		t.Errorf("error must name --yes:\n%s", out.String())
	}
}
