package cmd

import (
	"bufio"
	"fmt"
	"os"
	"strings"

	"github.com/mattn/go-isatty"
	"github.com/spf13/cobra"

	"github.com/alt-project/altctl/internal/output"
)

// stdinIsTerminal reports whether somebody is there to answer. Tests replace it.
var stdinIsTerminal = func() bool { return isatty.IsTerminal(os.Stdin.Fd()) }

func addYesFlag(cmd *cobra.Command) {
	cmd.Flags().BoolP("yes", "y", false, "do not ask before losing data (needed when stdin is not a terminal)")
}

// confirmLoss names the items that are about to be lost for good and returns
// nil only when the user agreed, by --yes or by typing "yes" on a terminal.
// The names go to stderr even with --quiet.
func confirmLoss(cmd *cobra.Command, warning string, items []string) error {
	if len(items) == 0 {
		return nil
	}

	list := warning + "\n  " + strings.Join(items, "\n  ") + "\n"
	if _, err := fmt.Fprint(cmd.ErrOrStderr(), list); err != nil {
		return err
	}
	if yes, _ := cmd.Flags().GetBool("yes"); yes {
		return nil
	}
	if !stdinIsTerminal() {
		return &output.CLIError{
			Summary:    "not confirmed; nothing was changed",
			Detail:     "standard input is not a terminal, so there is nobody to ask",
			Suggestion: "Pass --yes to go ahead",
			ExitCode:   output.ExitUsageError,
		}
	}

	if _, err := fmt.Fprint(cmd.ErrOrStderr(), "Type yes to go ahead: "); err != nil {
		return err
	}
	answer := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(cmd.InOrStdin()).ReadString('\n')
		answer <- strings.TrimSpace(line)
	}()
	select {
	case line := <-answer:
		if line == "yes" {
			return nil
		}
	case <-cmd.Context().Done():
	}
	return &output.CLIError{
		Summary:  "aborted; nothing was changed",
		ExitCode: output.ExitGeneral,
	}
}
