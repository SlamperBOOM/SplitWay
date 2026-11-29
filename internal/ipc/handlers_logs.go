package ipc

import "context"

// LogsExportResult is the logs.export result.
type LogsExportResult struct {
	Content string `json:"content"`
}

// RegisterLogs adds logs.export: the redacted service logs (FR-020). export is logging.Export
// bound to the log directory.
func RegisterLogs(r *Router, export func() (string, error)) {
	Register(r, "logs.export", func(context.Context, Empty) (LogsExportResult, error) {
		s, err := export()
		return LogsExportResult{Content: s}, err
	})
}
