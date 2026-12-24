//go:build !linux && !freebsd

package terminal

// restoreConsoleKeys has no console keyboard to restore here
func restoreConsoleKeys() {}

// disarmGuard has no guard to disarm here
func disarmGuard() {}

// restoreStderr has no stderr to give back here
func restoreStderr() {}
