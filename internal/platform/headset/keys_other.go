//go:build !linux

package headset

import (
	"context"
	"time"
)

// runKeys has no input devices to read away from Linux.
func runKeys(ctx context.Context, c *Controls, sys, dir string, every time.Duration) {}
