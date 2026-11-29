package cmd

import (
	"errors"

	"github.com/spf13/cobra"
	"github.com/term-llm/term-llm/internal/app/setup"
)

func init() {
	command := &cobra.Command{Use: "setup", Short: "Inspect and configure local providers"}
	command.AddCommand(setupJSONCommand("inspect", "Inspect configuration and local provider credentials", func(cmd *cobra.Command) error {
		return setup.InspectJSON(cmd.Context(), cmd.OutOrStdout())
	}), setupJSONCommand("apply", "Apply local provider selections from JSON on stdin", func(cmd *cobra.Command) error {
		return setup.ApplyJSON(cmd.Context(), cmd.InOrStdin(), cmd.OutOrStdout())
	}))
	rootCmd.AddCommand(command)
}

func setupJSONCommand(name, help string, run func(*cobra.Command) error) *cobra.Command {
	var jsonMode bool
	cmd := &cobra.Command{
		Use: name, Short: help, Args: cobra.NoArgs,
		Annotations: map[string]string{"isolated-startup": "true"},
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !jsonMode {
				return errors.New("--json is required")
			}
			return run(cmd)
		},
	}
	cmd.Flags().BoolVar(&jsonMode, "json", false, "Use the versioned JSON interface")
	return cmd
}
