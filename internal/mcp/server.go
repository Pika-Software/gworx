// Package mcp implements the GWorX Model Context Protocol server.
package mcp

import (
	"context"
	"fmt"
	"log/slog"
	"os"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// Run serves MCP over stdio until the client disconnects or ctx is cancelled.
func Run(ctx context.Context, version string) error {
	h, err := openHost(version)
	if err != nil {
		return err
	}
	defer h.close()

	server := sdk.NewServer(&sdk.Implementation{Name: "gworx", Version: version}, &sdk.ServerOptions{
		Instructions: "GWorX manages Garry's Mod Workshop addons, GMA files, and dedicated servers. " +
			"Look up Workshop items before downloading collections. Uploads need a Steam login " +
			"(gworx login, or the Steam client for the Steamworks backend). Dedicated servers are " +
			"kept alive by gworx serverd, so they survive MCP reconnects.",
		Logger: slog.New(slog.NewTextHandler(os.Stderr, nil)),
	})
	h.register(server)
	if err := server.Run(ctx, &sdk.StdioTransport{}); err != nil {
		return fmt.Errorf("mcp: %w", err)
	}
	return nil
}

func (h *host) register(server *sdk.Server) {
	h.registerStatus(server)
	h.registerWorkshop(server)
	h.registerGMA(server)
	h.registerServers(server)
}

func addTool[In, Out any](h *host, server *sdk.Server, name, desc string, fn func(context.Context, *sdk.CallToolRequest, In) (Out, error)) {
	sdk.AddTool(server, &sdk.Tool{Name: name, Description: desc},
		func(ctx context.Context, req *sdk.CallToolRequest, in In) (*sdk.CallToolResult, Out, error) {
			var zero Out
			if err := h.refresh(); err != nil {
				return nil, zero, err
			}
			out, err := fn(ctx, req, in)
			return nil, out, err
		})
}
