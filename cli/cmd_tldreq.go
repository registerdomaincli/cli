package cli

import (
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/registerdomaincli/cli/apitypes"
	"github.com/registerdomaincli/cli/cli/i18n"
	"github.com/spf13/cobra"
)

// Registry intake for TLDs with special requirements (.cat intended-use,
// .it PIN, .fr birthplace, …). Discovery is generic — the server proxies
// name.com's requirements document, the CLI renders whatever fields the
// registry demands — so no TLD is special-cased here.
//
// Agent contract mirrors the registrant one: --req field=value flags build
// the answers; anything missing on a non-TTY stdin fails naming the fields
// (never a hang). Humans on a TTY get a prompt per field, enum options
// listed by label.

// tldReqFlags collects --req field=value pairs (repeatable).
type tldReqFlags struct {
	pairs []string
}

func (f *tldReqFlags) add(cmd *cobra.Command) {
	cmd.Flags().StringArrayVar(&f.pairs, "req", nil,
		"registry requirement answer, field=value (repeat; run 'requirements <tld>' to list the fields)")
}

// collect parses the flag pairs; a malformed pair fails naming the flag.
func (f *tldReqFlags) collect() (map[string]string, error) {
	out := map[string]string{}
	for _, p := range f.pairs {
		k, v, ok := strings.Cut(p, "=")
		if !ok || strings.TrimSpace(k) == "" {
			return nil, fmt.Errorf("--req: want field=value, got %q", p)
		}
		out[strings.TrimSpace(k)] = v
	}
	return out, nil
}

// resolveTLDRequirements gathers the answers for one registration order:
// flag pairs first, then prompts for whatever is still missing (TTY only).
// The returned map is nil when the TLD has no intake fields. missing names
// the unanswered required fields for the agent error.
//
// Notices are ALWAYS printed (registry texts the customer must see before
// registering); required acknowledgements are answered with their fixed
// value when --yes is set, else prompted.
func resolveTLDRequirements(cmd *cobra.Command, app *App, domains []string, flags map[string]string) (map[string]string, error) {
	// Agent shortcut: without --req and without a TTY there is nobody to
	// prompt — skip the discovery round trip and let the server's order-time
	// validation answer with a 422 tld_requirements naming the fields. The
	// server-side gate is authoritative anyway (fail-closed); the preflight
	// exists for UX (prompts + notices BEFORE the quote), not for correctness.
	if len(flags) == 0 && !app.p.stdinIsTTY() {
		return nil, nil
	}
	// One fetch per unique TLD; the server caches 24h.
	byTLD := map[string]apitypes.TldRequirements{}
	for _, d := range domains {
		t := tldOfDomain(d)
		if t == "" {
			continue
		}
		if _, done := byTLD[t]; done {
			continue
		}
		req, err := app.Client.TLDRequirements(t)
		if err != nil {
			// An older server without the endpoint (404) means "no
			// requirements known here": proceed as for a plain TLD rather
			// than blocking every registration on a version skew.
			var apiErr *APIError
			if errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusNotFound {
				byTLD[t] = apitypes.TldRequirements{TLD: t}
				continue
			}
			return nil, fail(err)
		}
		byTLD[t] = req
	}
	if len(byTLD) == 0 {
		return nil, nil
	}
	out := map[string]string{}
	var missing []string
	for t, req := range byTLD {
		for _, n := range req.Notices {
			fmt.Fprintln(cmd.OutOrStdout(), i18n.T("tldreq.notice", "Text", n))
		}
		for _, f := range req.Fields {
			// Shared answers across TLDs of the same order: first TLD wins
			// a key; distinct keys never collide (they are registry names).
			v, ok := flags[f.Name]
			if !ok {
				v = out[f.Name]
				ok = v != ""
			}
			switch {
			case f.Type == "acknowledgement":
				// The fixed value echoes the customer's acceptance; --yes
				// (an approved order) IS the acceptance.
				if yesFlag || ok {
					out[f.Name] = f.Value
				} else if app.p.stdinIsTTY() {
					fmt.Fprintf(cmd.OutOrStdout(), "%s\n%s\n", f.Description, f.Label)
					if app.p.confirm("") {
						out[f.Name] = f.Value
					} else {
						missing = append(missing, "--req "+f.Name+"="+f.Value)
					}
				} else {
					missing = append(missing, "--req "+f.Name+"="+f.Value)
				}
			case v != "":
				out[f.Name] = v
			case f.Required:
				if app.p.stdinIsTTY() {
					out[f.Name] = promptRequirementField(cmd, app, f)
					if out[f.Name] == "" {
						missing = append(missing, "--req "+f.Name+"=<"+f.Type+">")
					}
				} else {
					missing = append(missing, "--req "+f.Name+"=<"+f.Type+">")
				}
			}
		}
		_ = t
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return nil, missingFlags(missing...)
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// promptRequirementField asks one field interactively; enum fields list the
// allowed values and re-ask until one matches.
func promptRequirementField(cmd *cobra.Command, app *App, f apitypes.TldRequirementField) string {
	out := cmd.OutOrStdout()
	fmt.Fprintln(out, f.Description)
	if f.Type == "enum" {
		vals := make([]string, 0, len(f.Options))
		for _, o := range f.Options {
			vals = append(vals, fmt.Sprintf("  %-20s %s", o.Value, o.Label))
		}
		fmt.Fprintln(out, strings.Join(vals, "\n"))
		for {
			v := strings.TrimSpace(app.p.required(f.Label))
			for _, o := range f.Options {
				if o.Value == v {
					return v
				}
			}
			fmt.Fprintln(out, i18n.T("tldreq.invalidOption"))
		}
	}
	return strings.TrimSpace(app.p.required(f.Label))
}

// tldOfDomain extracts the TLD (no dot, lowercase); "" when there is none.
func tldOfDomain(domain string) string {
	i := strings.LastIndex(domain, ".")
	if i < 0 {
		return ""
	}
	return strings.ToLower(domain[i+1:])
}

// newRequirementsCmd renders one TLD's requirements so an agent can build
// --req answers without guessing key names.
func newRequirementsCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "requirements <tld>",
		Short: i18n.T("requirements.short"),
		Long:  i18n.T("requirements.long"),
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := app.requireClient()
			if err != nil {
				return err
			}
			tld := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(args[0])), ".")
			req, err := c.TLDRequirements(tld)
			if err != nil {
				return fail(err)
			}
			if jsonFlag {
				return emitJSON(cmd, req)
			}
			out := cmd.OutOrStdout()
			if len(req.Notices) == 0 && len(req.Fields) == 0 {
				fmt.Fprintln(out, i18n.T("tldreq.none", "TLD", req.TLD))
				return nil
			}
			for _, n := range req.Notices {
				fmt.Fprintln(out, i18n.T("tldreq.notice", "Text", n))
			}
			for _, f := range req.Fields {
				reqd := ""
				if f.Required {
					reqd = " (required)"
				}
				fmt.Fprintf(out, "%s — %s%s\n", f.Name, f.Type, reqd)
				if f.Description != "" {
					fmt.Fprintln(out, "  "+f.Description)
				}
				for _, o := range f.Options {
					fmt.Fprintf(out, "  = %s  %s\n", o.Value, o.Label)
				}
			}
			return nil
		},
	}
}
