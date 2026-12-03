package cli

import (
	"fmt"

	"github.com/registerdomaincli/cli/apitypes"
	"github.com/registerdomaincli/cli/cli/i18n"
	"github.com/spf13/cobra"
)

func newCancelRegistrationCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "cancel-registration <domain>",
		Short: i18n.T("domains.cancelreg.short"),
		Long:  i18n.T("domains.cancelreg.long"),
		Args:  exactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, err := app.requireClient()
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()

			// Eligibility comes from one authoritative GET before anything
			// is asked for: the server names the upstream order, the exact
			// charge and whether the add-grace-period refund still exists.
			// An ineligible domain fails here: no prompt, no confirmation.
			elig, err := c.CancelRegistrationEligible(args[0])
			if err != nil {
				return fail(err)
			}
			if jsonFlag {
				return emitJSON(cmd, elig)
			}
			if !elig.Eligible {
				return nonCancellable(elig)
			}

			// Receipt the human approves: what is deleted, which order is
			// refunded, how much goes back and to the original method.
			fmt.Fprintln(out, i18n.T("domains.cancelreg.warning",
				"Name", elig.Domain,
				"Order", elig.OrderID,
				"Amount", formatMoney(elig.TotalCents, elig.Currency)))
			if elig.InvoiceNumber != "" {
				fmt.Fprintln(out, i18n.T("domains.cancelreg.invoice",
					"Invoice", elig.InvoiceNumber))
			}
			confirmed, err := requireYes(cmd, app)
			if err != nil {
				return err
			}
			if !confirmed {
				fmt.Fprintln(out, i18n.T("confirm.aborted"))
				return nil
			}

			resp, err := c.CancelRegistration(args[0])
			if err != nil {
				return fail(err)
			}
			if jsonFlag {
				return emitJSON(cmd, resp)
			}
			fmt.Fprintln(out, i18n.T("domains.cancelreg.done",
				"Name", elig.Domain, "Order", resp.OrderID))
			return nil
		},
	}
}

// nonCancellable turns a machine reason into the localized refusal: the
// command fails naming WHY the server will not cancel, so an agent can
// decide without a second round trip and a human sees the reason in their
// language before any confirmation is asked for.
func nonCancellable(e apitypes.CancelRegistrationEligibility) error {
	key := "err.cancelreg." + e.Reason
	msg := i18n.T(key, "Name", e.Domain)
	if msg == key { // unknown reason code: fall back to the server text
		if e.Message != "" {
			return fmt.Errorf("%s", e.Message)
		}
		return fmt.Errorf("%s", i18n.T("err.cancelreg.unknown", "Name", e.Domain))
	}
	return fmt.Errorf("%s", msg)
}
