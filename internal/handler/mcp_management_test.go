package handler

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func callMCPManagementTool[Out any](t *testing.T, client *mcp.ClientSession, name string, args any) Out {
	t.Helper()
	result, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if result.IsError {
		t.Fatalf("%s: %s", name, toolResultText(result))
	}
	data, err := json.Marshal(result.StructuredContent)
	if err != nil {
		t.Fatalf("%s: encode response: %v", name, err)
	}
	var out Out
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatalf("%s: decode response: %v", name, err)
	}
	return out
}

func requireMCPManagementToolError(t *testing.T, client *mcp.ClientSession, name string, args any, message string) {
	t.Helper()
	result, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	if !result.IsError || !strings.Contains(toolResultText(result), message) {
		t.Fatalf("%s: got %s, want tool error containing %q", name, toolResultText(result), message)
	}
}
