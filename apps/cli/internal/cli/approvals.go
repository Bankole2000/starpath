package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

// The approvals commands (TASK-025): operators list and decide the approval requests that
// sensitive actions create (BR-003; docs/ROADMAP.md, M2 wave contract, Approvals). A command
// whose request the gateway holds for approval exits 5 with the pending request
// (remote.Client.Do). --dry-run, --yes and --non-interactive never satisfy an approval: the
// gateway decides what needs one, and only `approvals approve` by a principal holding
// approvals:decide (operators) runs a held operation.

var approvalIDPattern = regexp.MustCompile(`^apr_[0-9a-f]{16}$`)

func newApprovalsCmd(app *App) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "approvals",
		Short: "List approval requests and approve or decline them (operators)",
		Long: "Sensitive actions requested by applications and agents (e.g. revoking another\n" +
			"principal's credential) wait for an operator's approval. An approved request runs its\n" +
			"operation exactly once; a declined one never runs. Applications and agents see only their\n" +
			"own requests.",
		Args: noArgs,
	}
	cmd.AddCommand(newApprovalsListCmd(app), newApprovalDecideCmd(app, "approve"), newApprovalDecideCmd(app, "decline"))
	return cmd
}

func newApprovalsListCmd(app *App) *cobra.Command {
	var status, cursor string
	var limit int
	cmd := &cobra.Command{
		Use:   "list [--status S] [--limit N] [--cursor C]",
		Short: "List approval requests, newest first",
		Long:  "--status is pending, approved, declined, expired or failed (default: all).",
		Args:  noArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			q := url.Values{}
			if status != "" {
				switch status {
				case "pending", "approved", "declined", "expired", "failed":
					q.Set("status", status)
				default:
					return errs.New(gen.ErrUsageInvalid, errs.WithMessage("--status must be pending, approved, declined, expired or failed."))
				}
			}
			c, err := app.gateway(cmd.Context())
			if err != nil {
				return err
			}
			var out gen.ApprovalRequestList
			if err := c.Do(cmd.Context(), http.MethodGet, withQuery("/v1/approvals", pageQuery(q, limit, cursor)), nil, &out); err != nil {
				return err
			}
			return app.Out.Result(out, func(w io.Writer) error {
				if len(out.Items) == 0 {
					_, err := io.WriteString(w, "No approval requests.\n")
					return err
				}
				tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
				_, _ = fmt.Fprintln(tw, "ID\tSTATUS\tACTION\tTARGET\tREQUESTED BY\tCREATED\tEXPIRES")
				for _, r := range out.Items {
					_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n", r.ID, display(string(r.Status)), display(r.Action), display(r.Target), principalText(r.RequestedBy),
						r.CreatedAt.Format(time.RFC3339), r.ExpiresAt.Format(time.RFC3339))
				}
				if err := tw.Flush(); err != nil {
					return err
				}
				return nextPage(w, out.NextCursor)
			})
		},
	}
	cmd.Flags().StringVar(&status, "status", "", "pending, approved, declined, expired or failed")
	listFlags(cmd, &limit, &cursor)
	return gatewayCmd(cmd)
}

func principalText(p gen.PrincipalRef) string {
	if p.Name != nil && *p.Name != "" {
		return fmt.Sprintf("%s %s (%s)", p.PrincipalType, display(*p.Name), p.PrincipalID)
	}
	return fmt.Sprintf("%s %s", p.PrincipalType, p.PrincipalID)
}

// display makes server-supplied text safe to print to a terminal: text with a control
// character or any other non-printable rune (a newline, an ANSI escape) is printed quoted
// and escaped, so it can't forge or overwrite the lines around it, such as an approval
// prompt's Action and Target. JSON printed for people goes through jsonBlock, which does
// the same for the runes encoding/json leaves as they are.
func display(s string) string {
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return strconv.Quote(s)
		}
	}
	return s
}

// newApprovalDecideCmd is `approvals approve` or `approvals decline`.
func newApprovalDecideCmd(app *App, verb string) *cobra.Command {
	var reason string
	var yes bool
	past, effect := "Approved", "Its operation runs once, now."
	if verb == "decline" {
		past, effect = "Declined", "Its operation never runs."
	}
	cmd := &cobra.Command{
		Use:   verb + " <approval ID> [--reason R] [--yes]",
		Short: map[string]string{"approve": "Approve a pending request; its operation runs exactly once", "decline": "Decline a pending request; its operation never runs"}[verb],
		Long: "Shows the request and its preview, then asks for confirmation, or needs --yes when it can't\n" +
			"ask (--non-interactive, --json, no terminal). --dry-run shows the request and decides\n" +
			"nothing. Only operators (approvals:decide) decide; a request already decided answers\n" +
			"APPROVAL_ALREADY_DECIDED. --reason is kept with the request and its audit record.",
		Args: oneArg("an approval ID"),
		RunE: func(cmd *cobra.Command, args []string) error {
			id := args[0]
			if !approvalIDPattern.MatchString(id) {
				return errs.New(gen.ErrUsageInvalid, errs.WithMessage("%q is not an approval ID.", id),
					errs.WithHint("Approval IDs are apr_ and 16 hexadecimal digits; `starpath approvals list` shows them."))
			}
			if utf8.RuneCountInString(reason) > 500 {
				return errs.New(gen.ErrUsageInvalid, errs.WithMessage("--reason is at most 500 characters."))
			}
			if !yes && !app.Globals.DryRun && !app.CanPrompt() {
				return errs.New(gen.ErrUsageInvalid,
					errs.WithMessage("Deciding an approval request needs confirmation."),
					errs.WithHint("Add --yes to confirm, or run it in a terminal without --non-interactive."))
			}
			c, err := app.gateway(cmd.Context())
			if err != nil {
				return err
			}
			var req gen.ApprovalRequest
			if err := c.Do(cmd.Context(), http.MethodGet, "/v1/approvals/"+url.PathEscape(id), nil, &req); err != nil {
				return err
			}
			if app.Globals.DryRun {
				app.Out.Infof("Dry run: approval request %s was not %sd.", id, verb)
				return app.Out.Result(req, approvalHuman(req, "Would "+verb))
			}
			if !yes {
				_ = approvalHuman(req, "")(app.Env.Stderr)
				if !app.confirmYes(fmt.Sprintf("%s %s on %s? %s [y/N] ", map[string]string{"approve": "Approve", "decline": "Decline"}[verb], display(req.Action), display(req.Target), effect)) {
					return errs.New(gen.ErrInterrupted, errs.WithMessage("Cancelled: the request was not %sd.", verb))
				}
			}
			var body any
			if reason != "" {
				body = gen.ApprovalDecision{Reason: &reason}
			}
			var out gen.ApprovalRequest
			if err := c.Do(cmd.Context(), http.MethodPost, "/v1/approvals/"+url.PathEscape(id)+"/"+verb, body, &out); err != nil {
				return err
			}
			if out.Status == gen.ApprovalRequestStatusFailed {
				app.Out.Warnf("The request was approved, but its operation failed; the error is in its result.")
			}
			return app.Out.Result(out, approvalHuman(out, past))
		},
	}
	cmd.Flags().StringVar(&reason, "reason", "", "why, kept with the request and its audit record (at most 500 characters)")
	cmd.Flags().BoolVar(&yes, "yes", false, verb+" without asking")
	return gatewayCmd(cmd)
}

func approvalHuman(r gen.ApprovalRequest, verb string) func(io.Writer) error {
	return func(w io.Writer) error {
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		if verb != "" {
			_, _ = fmt.Fprintf(tw, "%s approval request %s.\n", verb, r.ID)
		}
		_, _ = fmt.Fprintf(tw, "ID\t%s\nStatus\t%s\nAction\t%s\nTarget\t%s\nRequested by\t%s\nCreated\t%s\nExpires\t%s\n",
			r.ID, display(string(r.Status)), display(r.Action), display(r.Target), principalText(r.RequestedBy), r.CreatedAt.Format(time.RFC3339), r.ExpiresAt.Format(time.RFC3339))
		if r.DecidedBy != nil {
			_, _ = fmt.Fprintf(tw, "Decided by\t%s\n", principalText(*r.DecidedBy))
		}
		if r.Reason != nil {
			_, _ = fmt.Fprintf(tw, "Reason\t%s\n", display(*r.Reason))
		}
		if err := tw.Flush(); err != nil {
			return err
		}
		if err := jsonBlock(w, "Preview", r.Preview); err != nil {
			return err
		}
		if len(r.Result) > 0 {
			return jsonBlock(w, "Result", r.Result)
		}
		return nil
	}
}

// jsonBlock prints a titled, indented JSON value (a preview or a result).
func jsonBlock(w io.Writer, title string, v any) error {
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("  ", "  ")
	if err := enc.Encode(v); err != nil {
		return err
	}
	_, err := fmt.Fprintf(w, "%s:\n  %s", title, escapeJSONText(buf.String()))
	return err
}

// escapeJSONText escapes, as \uXXXX, every rune of encoded JSON that is neither a newline
// nor printable. encoding/json escapes only the controls below U+0020 (and U+2028, U+2029);
// it leaves DEL, the C1 controls (U+009B acts as ESC [ on some terminals) and
// bidirectional overrides such as U+202E as they are, and text the requester chose, like
// an agent's name in a preview, could use them to hide or reorder what the operator is
// shown. Such runes can only occur inside JSON strings, so the result is still valid JSON
// with the same value.
func escapeJSONText(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n' || unicode.IsPrint(r):
			b.WriteRune(r)
		case r > 0xFFFF:
			r1, r2 := utf16.EncodeRune(r)
			fmt.Fprintf(&b, "\\u%04x\\u%04x", r1, r2)
		default:
			fmt.Fprintf(&b, "\\u%04x", r)
		}
	}
	return b.String()
}
