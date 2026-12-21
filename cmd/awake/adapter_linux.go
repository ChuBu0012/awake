//go:build linux

package main

import (
	"context"

	"awake/internal/engine"
	"awake/internal/platform/linux"
)

func newPlatformAdapter() engine.Adapter {
	return linux.New()
}

func runInternalPlatformCommand(context.Context, []string) (bool, error) {
	return false, nil
}
