//go:build windows

package main

import (
	"context"
	"strconv"

	"awake/internal/engine"
	"awake/internal/platform/windows"
)

func newPlatformAdapter() engine.Adapter {
	return windows.New()
}

func runInternalPlatformCommand(ctx context.Context, args []string) (bool, error) {
	if len(args) == 0 || args[0] != "__win-hold" {
		return false, nil
	}
	ownerPID := 0
	keepDisplay := false
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--owner-pid":
			if i+1 < len(args) {
				if pid, err := strconv.Atoi(args[i+1]); err == nil && pid > 0 {
					ownerPID = pid
				}
				i++
			}
		case "--display":
			keepDisplay = true
		}
	}
	return true, windows.RunHoldWorker(ctx, ownerPID, keepDisplay)
}
