package cli

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/spacelions/zhongkui/internal/auth"
)

// Auth is what zk auth runs of zk's keys: it logs in with a key, says
// whether Linear accepts the key that zk would use, and logs out. Nothing in
// it returns a key. cmd/zk hands in auth.Keys.
type Auth interface {
	// Login keeps key once Linear accepted it, and returns the name of its
	// user.
	Login(ctx context.Context, key string) (string, error)
	// Status asks Linear about the key that zk would use.
	Status(ctx context.Context) (auth.Status, error)
	// Logout removes the kept key.
	Logout(ctx context.Context) error
}

// onlyService is the service that zk auth keeps a key for.
const onlyService = "linear"

// authHelp is the help of zk auth.
const authHelp = "zk auth keeps the keys for outside services. Linear is " +
	"the only service.\n\n" +
	"zk uses the key in LINEAR_API_KEY when it is set and not empty, and " +
	"otherwise the one in the keychain: on macOS, the default keychain, " +
	"which is the login keychain unless you changed it. The entry is a " +
	"generic password with the service name zk:linear and the account name " +
	"zk.\n\n" +
	"LINEAR_API_URL is the address of Linear's API, " +
	"https://api.linear.app when it is not set. The key is sent there and " +
	"nowhere else.\n\n" +
	"zk never shows a key."

// newAuth builds zk auth and its commands, which run keys and read the key
// from stdin. No usage error under it repeats what was typed, since a key can
// be typed in the wrong place. What Linear wrote, a user's name or the text of
// an error, is cleaned as line cleans it before it is printed.
func newAuth(keys Auth, stdin io.Reader) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "auth",
		Short: "Keep the keys for outside services",
		Long:  authHelp,
		Args:  noWords("zk auth takes login, status or logout"),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	// status and logout inherit it.
	cmd.SetFlagErrorFunc(flagError(
		"zk auth takes only the flags that --help lists, with their values",
	))
	cmd.AddCommand(newLogin(keys, stdin), newStatus(keys), newLogout(keys))
	return cmd
}

// noWords takes no argument, and gives message in place of cobra's error,
// which repeats the argument.
func noWords(message string) cobra.PositionalArgs {
	return func(_ *cobra.Command, args []string) error {
		if len(args) > 0 {
			return errors.New(message)
		}
		return nil
	}
}

// flagError gives message in place of an error from parsing the flags, which
// can repeat what was typed.
func flagError(message string) func(*cobra.Command, error) error {
	return func(*cobra.Command, error) error {
		return errors.New(message)
	}
}

// checkService fails for a service that zk auth does not know.
func checkService(name string) error {
	if name != onlyService {
		return errors.New("the only service is " + onlyService)
	}
	return nil
}

// newLogin builds zk auth login.
func newLogin(keys Auth, stdin io.Reader) *cobra.Command {
	var withToken bool
	cmd := &cobra.Command{
		Use:   "login linear --with-token",
		Short: "Keep a key in the keychain",
		Long: "zk auth login linear --with-token reads a key from standard " +
			"input, asks Linear whether it accepts it, and only then keeps it " +
			"in the keychain, in place of any that is kept. For example: " +
			"pbpaste | zk auth login linear --with-token",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkService(args[0]); err != nil {
				return err
			}
			if !withToken {
				return errors.New("zk auth login reads the key from standard " +
					"input: add --with-token")
			}
			key, err := readKey(cmd.Context(), stdin)
			if err != nil {
				return err
			}
			name, err := keys.Login(cmd.Context(), key)
			if err != nil {
				return cleaned(err)
			}
			return say(cmd, fmt.Sprintf("Linear accepted the key of %s. zk "+
				"keeps it in the keychain as zk:linear.", line(name)))
		},
	}
	cmd.Flags().BoolVar(&withToken, "with-token", false,
		"read the key from standard input")
	cmd.SetFlagErrorFunc(flagError(
		"zk auth login takes only --with-token, with no value",
	))
	return cmd
}

// readKey reads the key from stdin, to its end, as it is: auth drops the
// blanks around it. A nil stdin is empty. It gives up when ctx is canceled, as
// Ctrl-C does, since a read alone would go on waiting.
func readKey(ctx context.Context, stdin io.Reader) (string, error) {
	if stdin == nil {
		return "", nil
	}
	type read struct {
		data []byte
		err  error
	}
	done := make(chan read, 1)
	go func() {
		data, err := io.ReadAll(stdin)
		done <- read{data, err}
	}()
	select {
	case <-ctx.Done():
		return "", fmt.Errorf(
			"reading the key from standard input was interrupted: %w",
			ctx.Err(),
		)
	case r := <-done:
		if r.err != nil {
			return "", fmt.Errorf(
				"reading the key from standard input: %w", r.err,
			)
		}
		return string(r.data), nil
	}
}

// newStatus builds zk auth status.
func newStatus(keys Auth) *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Say whether the services accept their keys",
		Long: "zk auth status asks Linear whether it accepts the key that zk " +
			"would use, and says where that key comes from. It exits with code " +
			"1 when Linear refuses it.",
		Args: noWords("zk auth status takes no argument"),
		RunE: func(cmd *cobra.Command, _ []string) error {
			status, err := keys.Status(cmd.Context())
			if err != nil {
				return cleaned(err)
			}
			err = say(cmd, statusLine(status))
			if !status.Refused {
				return err
			}
			if err != nil {
				// Exit code 1 still says that the key was refused.
				logger := newLogger(cmd.ErrOrStderr(), false)
				logger.Error("cannot write the status", "error", err)
			}
			return ErrChecksFailed
		},
	}
}

// statusLine says what status reports.
func statusLine(status auth.Status) string {
	if !status.Found {
		return "No service has a key."
	}
	from := "from the keychain"
	if status.FromEnv {
		from = "from the environment (LINEAR_API_KEY)"
	}
	if status.Refused {
		return "linear: Linear refuses the key " + from
	}
	return "linear: Linear accepts the key of " + line(status.Name) + ", " + from
}

// newLogout builds zk auth logout.
func newLogout(keys Auth) *cobra.Command {
	return &cobra.Command{
		Use:   "logout linear",
		Short: "Remove a key from the keychain",
		Long: "zk auth logout linear removes Linear's key from the keychain. " +
			"LINEAR_API_KEY, when it is set, stays as it is.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := checkService(args[0]); err != nil {
				return err
			}
			if err := keys.Logout(cmd.Context()); err != nil {
				return err
			}
			return say(cmd, "Removed the Linear key from the keychain.")
		},
	}
}

// say writes line, the command's result, to standard output.
func say(cmd *cobra.Command, line string) error {
	_, err := fmt.Fprintln(cmd.OutOrStdout(), line)
	return err
}
