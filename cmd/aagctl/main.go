// Command aagctl is a tiny agent client: it calls one tool of the gate's MCP server and prints the
// result. A tool error exits 1 with the error text on stderr.
//
//	aagctl -token T -url http://127.0.0.1:8090/mcp call claim_task '{}'
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "aagctl:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	fs := flag.NewFlagSet("aagctl", flag.ContinueOnError)
	token := fs.String("token", os.Getenv("AAG_TOKEN"), "bearer token (AAG_TOKEN)")
	url := fs.String("url", "http://127.0.0.1:8090/mcp", "MCP endpoint")
	if err := fs.Parse(args); err != nil {
		return err
	}
	rest := fs.Args()
	if len(rest) < 2 || rest[0] != "call" || len(rest) > 3 {
		return fmt.Errorf("usage: aagctl -token T -url U call <tool> ['<json arguments>']")
	}
	var arguments map[string]any
	if len(rest) == 3 {
		if err := json.Unmarshal([]byte(rest[2]), &arguments); err != nil {
			return fmt.Errorf("arguments are not a JSON object: %w", err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return call(ctx, *url, *token, rest[1], arguments)
}

// call runs one tool and prints its text.
func call(ctx context.Context, url, token, tool string, arguments map[string]any) error {
	transport := &mcp.StreamableClientTransport{
		Endpoint:             url,
		HTTPClient:           &http.Client{Transport: bearer{token: token, next: http.DefaultTransport}},
		DisableStandaloneSSE: true,
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "aagctl", Version: "1.0.0"}, nil)
	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer func() { _ = session.Close() }()
	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: arguments})
	if err != nil {
		return err
	}
	text := resultText(res)
	if res.IsError {
		return fmt.Errorf("tool error: %s", text)
	}
	fmt.Println(text)
	return nil
}

func resultText(res *mcp.CallToolResult) string {
	var parts []string
	for _, c := range res.Content {
		if t, ok := c.(*mcp.TextContent); ok {
			parts = append(parts, t.Text)
		}
	}
	return strings.Join(parts, "\n")
}

// bearer adds the Authorization header to every request.
type bearer struct {
	token string
	next  http.RoundTripper
}

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return b.next.RoundTrip(r)
}
