package main

import (
	"log/slog"

	"splitway/internal/platform/windows"
	"splitway/internal/store"
)

func recovery(st *store.Store, log *slog.Logger, filters windows.FilterManager, workDir string) windows.Recovery {
	return windows.Recovery{
		WorkDir:  workDir,
		Filters:  filters,
		Adapters: newStaleExits(windows.NewExitRoutes(), findEngines()),
		DNS:      windows.NoopDNS{}, // system DNS is never changed (strict_route, research R1)
		Store:    st,
		Log:      log,
	}
}
