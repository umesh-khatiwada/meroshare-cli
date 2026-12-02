// Command meroshare-mcp is a Model Context Protocol server for CDSC MeroShare,
// speaking JSON-RPC over stdio. All diagnostics go to stderr; stdout belongs
// to the MCP transport.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"syscall"

	"meroshare-cli/internal/mcpserver"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// version is set at build time via -ldflags "-X main.version=...".
var version = "dev"

func main() {
	log.SetOutput(os.Stderr)
	if len(os.Args) > 1 && (os.Args[1] == "--version" || os.Args[1] == "-v") {
		fmt.Fprintln(os.Stderr, "meroshare-mcp", version)
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := mcpserver.New(version).Run(ctx, &mcp.StdioTransport{}); err != nil && ctx.Err() == nil {
		log.Printf("meroshare-mcp: %v", err)
		os.Exit(1)
	}
}
