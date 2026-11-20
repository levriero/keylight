// Command keylight provides a keyboard-driven terminal controller for one
// Elgato Key Light on the local network.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"syscall"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/term"

	"git.yomimasu.net/lvr/keylight/internal/light"
	"git.yomimasu.net/lvr/keylight/internal/tui"
)

const version = "0.1.0"

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, in, out *os.File, stderr io.Writer) int {
	flags := flag.NewFlagSet("keylight", flag.ContinueOnError)
	flags.SetOutput(stderr)
	target := flags.String("host", "", "light hostname or IP with optional port (default 9123)")
	showVersion := flags.Bool("version", false, "print the version")
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: keylight --host HOST[:PORT]")
		fmt.Fprintln(stderr, "       keylight --help | --version")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	if flags.NArg() != 0 {
		fmt.Fprintln(stderr, "keylight: unexpected positional arguments")
		flags.Usage()
		return 2
	}
	if *showVersion {
		fmt.Fprintln(out, "keylight", version)
		return 0
	}
	if *target == "" {
		fmt.Fprintln(stderr, "keylight: --host is required")
		flags.Usage()
		return 2
	}
	client, err := light.New(*target)
	if err != nil {
		fmt.Fprintf(stderr, "keylight: invalid --host: %v\n", err)
		return 2
	}
	defer client.CloseIdleConnections()
	if !term.IsTerminal(in.Fd()) || !term.IsTerminal(out.Fd()) {
		fmt.Fprintln(stderr, "keylight: interactive terminal required on stdin and stdout")
		return 1
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	deviceCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	program := tea.NewProgram(tui.New(deviceCtx, cancel, client, client.Address()),
		tea.WithContext(ctx), tea.WithoutSignalHandler(), tea.WithInput(in), tea.WithOutput(out))
	if _, err := program.Run(); err != nil && ctx.Err() == nil {
		fmt.Fprintf(stderr, "keylight: %v\n", err)
		return 1
	}
	return 0
}
