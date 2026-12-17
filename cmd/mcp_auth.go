package cmd

import (
	"github.com/spf13/cobra"
	"github.com/term-llm/term-llm/internal/app/mcpauth"
)

var (
	mcpLoginForce            bool
	mcpLoginNoBrowser        bool
	mcpLoginMCPConfigs       []string
	mcpLoginStrictMCPConfig  bool
	mcpLogoutLocal           bool
	mcpLogoutMCPConfigs      []string
	mcpLogoutStrictMCPConfig bool
)

var mcpLoginCmd = &cobra.Command{
	Use:               "login <name>",
	Short:             "Sign in to a remote MCP server",
	Args:              cobra.ExactArgs(1),
	ValidArgsFunction: MCPServerArgCompletion,
	RunE:              mcpLogin,
}

var mcpStatusCmd = &cobra.Command{
	Use:               "status [name]",
	Short:             "Show MCP transport and authentication status",
	Args:              cobra.MaximumNArgs(1),
	ValidArgsFunction: MCPServerArgCompletion,
	RunE:              mcpStatus,
}

var mcpLogoutCmd = &cobra.Command{
	Use:               "logout <name>",
	Short:             "Revoke and remove an MCP OAuth grant",
	Args:              cobra.ExactArgs(1),
	ValidArgsFunction: MCPServerArgCompletion,
	RunE:              mcpLogout,
}

func init() {
	mcpLoginCmd.Flags().BoolVar(&mcpLoginForce, "force", false, "Sign in again even when the current grant is valid")
	mcpLoginCmd.Flags().BoolVar(&mcpLoginNoBrowser, "no-browser", false, "Print the authorization URL without opening a browser")
	AddMCPConfigFlags(mcpLoginCmd, &mcpLoginMCPConfigs, &mcpLoginStrictMCPConfig)
	mcpLogoutCmd.Flags().BoolVar(&mcpLogoutLocal, "local-only", false, "Remove local credentials without remote revocation")
	AddMCPConfigFlags(mcpLogoutCmd, &mcpLogoutMCPConfigs, &mcpLogoutStrictMCPConfig)
	mcpCmd.AddCommand(mcpLoginCmd, mcpStatusCmd, mcpLogoutCmd)
}

func mcpLogin(cmd *cobra.Command, args []string) error {
	return mcpauth.Login(cmd.Context(), args[0], mcpauth.LoginOptions{
		Force:           mcpLoginForce,
		NoBrowser:       mcpLoginNoBrowser,
		MCPConfigs:      append([]string(nil), mcpLoginMCPConfigs...),
		StrictMCPConfig: mcpLoginStrictMCPConfig,
	}, cmd.OutOrStdout(), cmd.ErrOrStderr())
}

func mcpStatus(cmd *cobra.Command, args []string) error {
	name := ""
	if len(args) == 1 {
		name = args[0]
	}
	return mcpauth.Status(name, cmd.OutOrStdout())
}

func mcpLogout(cmd *cobra.Command, args []string) error {
	return mcpauth.Logout(cmd.Context(), args[0], mcpauth.LogoutOptions{
		LocalOnly:       mcpLogoutLocal,
		MCPConfigs:      append([]string(nil), mcpLogoutMCPConfigs...),
		StrictMCPConfig: mcpLogoutStrictMCPConfig,
	}, cmd.OutOrStdout())
}
