package mcp

import "context"

const DiagnosticsTool = "get_diagnostics"

func Diagnostics(report func(ctx context.Context) any) Tool {
	return Tool{
		Name:        DiagnosticsTool,
		Title:       "Server diagnostics",
		Description: "The state of the server this connection reaches and the infrastructure it runs on: build version, commit and hub command set, the machine and its uptime, Postgres pool use and round-trip time, blob store round-trip time, request rate, latency, CPU and garbage collector CPU by route over the last 5 and 60 minutes, background CPU, commands by outcome, the heap in use, the request summary /healthz carries for the last 5 and 60 minutes (requests per route by status, the median and p95 of total time and of each step, CPU and garbage collector CPU per route, process CPU, heap in use and commands by outcome with each refusal's reason), and the ledger head. It names no secret, address or credential.",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{}, "additionalProperties": false},
		Run: func(ctx context.Context, c Call) (any, error) {
			if err := c.Bind(&struct{}{}); err != nil {
				return nil, err
			}
			return report(ctx), nil
		},
	}
}
