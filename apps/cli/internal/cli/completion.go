package cli

import (
	"bytes"
	"io"

	"github.com/spf13/cobra"

	"github.com/Bankole2000/starpath/packages/contracts/gen"
	"github.com/Bankole2000/starpath/packages/core/errs"
)

var shells = []string{"bash", "zsh", "fish", "powershell"}

type completionResult struct {
	Shell  string `json:"shell"`
	Script string `json:"script"`
}

func newCompletionCmd(app *App) *cobra.Command {
	return &cobra.Command{
		Use:   "completion <bash|zsh|fish|powershell>",
		Short: "Print the shell completion script",
		Long: "Print the completion script for a shell. Load it in the current shell with, for example:\n\n" +
			"  bash:        source <(starpath completion bash)\n" +
			"  zsh:         source <(starpath completion zsh)\n" +
			"  fish:        starpath completion fish | source\n" +
			"  PowerShell:  starpath completion powershell | Out-String | Invoke-Expression",
		ValidArgs: shells,
		Args: func(cmd *cobra.Command, args []string) error {
			if len(args) != 1 || !contains(shells, args[0]) {
				return errs.New(gen.ErrUsageInvalid,
					errs.WithMessage("Name one shell: bash, zsh, fish or powershell."),
					errs.WithHint("For example: starpath completion bash"))
			}
			return nil
		},
		RunE: func(cmd *cobra.Command, args []string) error {
			var buf bytes.Buffer
			root := cmd.Root()
			var err error
			switch args[0] {
			case "bash":
				err = root.GenBashCompletionV2(&buf, true)
			case "zsh":
				err = root.GenZshCompletion(&buf)
			case "fish":
				err = root.GenFishCompletion(&buf, true)
			case "powershell":
				err = root.GenPowerShellCompletionWithDesc(&buf)
			}
			if err != nil {
				return err
			}
			return app.Out.Result(completionResult{Shell: args[0], Script: buf.String()}, func(w io.Writer) error {
				_, err := w.Write(buf.Bytes())
				return err
			})
		},
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
