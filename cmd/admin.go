package cmd

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"

	"github.com/dm0275/mcrun/pkg/auth"
	"github.com/dm0275/mcrun/pkg/minecraft"
	"github.com/spf13/cobra"
	"golang.org/x/term"
)

func newAccountCmd(name string) *cobra.Command {
	admin := &cobra.Command{Use: name, Short: "Manage local dashboard accounts"}
	var role string
	var stdin bool
	set := &cobra.Command{
		Use:   "set USERNAME",
		Args:  cobra.ExactArgs(1),
		Short: "Create a local account or reset its password and role",
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := minecraft.McRunHomeDir()
			if err != nil {
				return err
			}
			if role == "" && name == "admin" {
				role = auth.Admin
			}
			if !auth.ValidRole(role) {
				return errors.New("set --role to admin, creator, operator or player")
			}
			local := auth.Local{Directory: dir}
			password, err := readAccountPassword(cmd, stdin, local, role)
			if err != nil {
				return err
			}
			if err := local.SetAccount(args[0], password, role); err != nil {
				return err
			}
			auditAccount("set", args[0], role)
			cmd.Printf("Saved %s account %s.\n", role, args[0])
			return nil
		},
	}
	set.Flags().StringVar(&role, "role", "", "Dashboard role (admin, creator, operator or player)")
	set.Flags().BoolVar(&stdin, "password-stdin", false, "Read a password from standard input without prompting")
	admin.AddCommand(set, &cobra.Command{
		Use:   "role USERNAME ROLE",
		Short: "Change a local account's role and revoke existing sessions",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := minecraft.McRunHomeDir()
			if err != nil {
				return err
			}
			if err := (auth.Local{Directory: dir}).ChangeRole(args[0], args[1]); err != nil {
				return err
			}
			auditAccount("role", args[0], args[1])
			return nil
		},
	}, &cobra.Command{
		Use:   "remove USERNAME",
		Args:  cobra.ExactArgs(1),
		Short: "Remove an account and revoke their sessions",
		RunE: func(cmd *cobra.Command, args []string) error {
			dir, err := minecraft.McRunHomeDir()
			if err != nil {
				return err
			}
			if err := (auth.Local{Directory: dir}).RemoveAccount(args[0]); err != nil {
				return err
			}
			auditAccount("remove", args[0], "")
			return nil
		},
	})
	for _, action := range []string{"suspend", "reactivate"} {
		description := "Block sign-in and end sessions without removing worlds"
		if action == "reactivate" {
			description = "Restore sign-in for a suspended account"
		}
		admin.AddCommand(&cobra.Command{
			Use:   action + " USERNAME",
			Short: description,
			Args:  cobra.ExactArgs(1),
			RunE: func(cmd *cobra.Command, args []string) error {
				dir, err := minecraft.McRunHomeDir()
				if err != nil {
					return err
				}
				if err := (auth.Local{Directory: dir}).SetSuspended(args[0], action == "suspend"); err != nil {
					return err
				}
				auditAccount(action, args[0], "")
				return nil
			},
		})
	}
	return admin
}

func auditAccount(action, username, role string) {
	slog.Info("account audit", "uid", os.Geteuid(), "action", action, "target", username, "role", role)
}

func readAccountPassword(cmd *cobra.Command, stdin bool, local auth.Local, role string) (string, error) {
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
	minimum, err := local.MinimumPasswordLength(role)
	if err != nil {
		return "", err
	}
	password, err := prompt(fmt.Sprintf("New password (%d+ characters, no whitespace): ", minimum))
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
