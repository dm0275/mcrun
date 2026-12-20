package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/dm0275/mcrun/pkg/auth"
	"github.com/dm0275/mcrun/pkg/minecraft"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

func newAdminCmd() *cobra.Command {
	admin := &cobra.Command{Use: "admin", Short: "Manage local dashboard administrators"}
	var stdin bool
	set := &cobra.Command{
		Use:   "set USERNAME",
		Args:  cobra.ExactArgs(1),
		Short: "Create an administrator or reset their password",
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := minecraft.McRunHomeDir()
			if err != nil {
				return err
			}
			password, err := readAdminPassword(cmd, stdin)
			if err != nil {
				return err
			}
			if err := (auth.Local{Directory: dir}).SetAdmin(args[0], password); err != nil {
				return err
			}
			cmd.Printf("Saved administrator %s. Sign in with the new password.\n", args[0])
			return nil
		},
	}
	set.Flags().BoolVar(&stdin, "password-stdin", false, "Read a password from standard input without prompting")
	admin.AddCommand(set, &cobra.Command{
		Use:   "remove USERNAME",
		Args:  cobra.ExactArgs(1),
		Short: "Remove an administrator and revoke their sessions",
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := minecraft.McRunHomeDir()
			if err != nil {
				return err
			}
			return (auth.Local{Directory: dir}).RemoveAdmin(args[0])
		},
	})
	return admin
}

func readAdminPassword(cmd *cobra.Command, stdin bool) (string, error) {
	if stdin {
		data, err := io.ReadAll(io.LimitReader(cmd.InOrStdin(), 1027))
		if err != nil {
			return "", err
		}
		return strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r"), nil
	}
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		return "", errors.New("use an interactive terminal or --password-stdin")
	}
	prompt := func(label string) (string, error) {
		fmt.Fprint(cmd.ErrOrStderr(), label)
		password, err := term.ReadPassword(fd)
		fmt.Fprintln(cmd.ErrOrStderr())
		return string(password), err
	}
	password, err := prompt("New password (15+ characters): ")
	if err != nil {
		return "", err
	}
	confirm, err := prompt("Confirm password: ")
	if err != nil {
		return "", err
	}
	if password != confirm {
		return "", errors.New("passwords do not match")
	}
	return password, nil
}
