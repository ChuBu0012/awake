//go:build darwin

package main

import (
	"context"

	"awake/internal/engine"
	"awake/internal/platform/macos"
)

func newPlatformAdapter() engine.Adapter {
	return macos.New()
}

func runInternalPlatformCommand(context.Context, []string) (bool, error) {
	return false, nil
}
