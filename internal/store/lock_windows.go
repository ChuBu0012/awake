//go:build windows

package store

import (
	"context"
	"fmt"
	"os"
	"syscall"
	"time"
	"unsafe"
)

var (
	kernel32Lock   = syscall.NewLazyDLL("kernel32.dll")
	procLockFileEx = kernel32Lock.NewProc("LockFileEx")
)

const (
	lockfileExclusiveLock   = 0x00000002
	lockfileFailImmediately = 0x00000001
)

func acquireLock(ctx context.Context, path string, waitLimit time.Duration) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open Awake state lock: %w", err)
	}
	deadline := time.Now().Add(waitLimit)
	var overlapped syscall.Overlapped
	for {
		r1, _, _ := procLockFileEx.Call(
			file.Fd(),
			uintptr(lockfileExclusiveLock|lockfileFailImmediately),
			0,
			1,
			0,
			uintptr(unsafe.Pointer(&overlapped)),
		)
		if r1 != 0 {
			return file, nil
		}
		if err := ctx.Err(); err != nil {
			file.Close()
			return nil, err
		}
		if !time.Now().Before(deadline) {
			file.Close()
			return nil, ErrLockTimeout
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func ownedByCurrentUser(os.FileInfo) bool { return true }
