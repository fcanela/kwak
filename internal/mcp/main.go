package mcp

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"runtime"
	"strings"

	"github.com/fcanela/kwak/internal/harness"
	"github.com/fcanela/kwak/internal/ipc"
	"github.com/fcanela/kwak/internal/paths"
	"github.com/fcanela/kwak/internal/proc"
	"github.com/fcanela/kwak/internal/wire"
)

// MainFunc is the shape of a kwak subcommand.
type MainFunc func(args []string, stdin io.Reader, stdout, stderr io.Writer) int

// NewMain returns `kwak mcp --harness <harness>`. procs is read only on Windows, for the
// chain the client sends. start starts the listener at a send that finds it down (IPC.Start).
func NewMain(procs proc.Reader, start func() error) MainFunc {
	chain := proc.ClientChain(runtime.GOOS, procs)
	return func(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
		return mainWith(args, stdin, stdout, stderr, os.Getenv, paths.SocketPath, chain, start)
	}
}

func mainWith(args []string, stdin io.Reader, stdout, stderr io.Writer, getenv func(string) string,
	socket func() (string, error), chain func() []proc.ID, start func() error) int {
	fs := flag.NewFlagSet("kwak mcp", flag.ContinueOnError)
	fs.SetOutput(stderr)
	names := strings.Join(harness.Names(), "|")
	name := fs.String("harness", "", names)
	if err := fs.Parse(args); err != nil {
		return 2
	}
	h, ok := harness.Lookup(wire.Harness(*name))
	if !ok || fs.NArg() != 0 {
		fmt.Fprintf(stderr, "usage: kwak mcp --harness <%s>\n", names)
		return 2
	}
	b := &IPC{
		Dial: func(ctx context.Context) (net.Conn, error) {
			path, err := socket()
			if err != nil {
				return nil, err
			}
			return ipc.Dial(ctx, path, nil)
		},
		Hello: func() wire.MCPHello {
			hello := wire.MCPHello{V: wire.ProtocolVersion, Kwak: wire.Version, Op: wire.OpMCPHello, Harness: h.Name}
			if h.EnvSession != "" {
				hello.EnvSession = getenv(h.EnvSession)
			}
			if chain != nil {
				hello.Chain = chain()
			}
			return hello
		},
		Log:   stderr,
		Start: start,
	}
	defer b.Close()
	if err := Serve(context.Background(), stdin, stdout, Tools(), b); err != nil {
		fmt.Fprintf(stderr, "kwak mcp: %v\n", err)
		return 1
	}
	return 0
}
