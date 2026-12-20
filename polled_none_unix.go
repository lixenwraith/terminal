//go:build unix && !linux && !freebsd

package terminal

// openPolled opens nothing here: no way to a description of the terminal's own
// that kqueue wakes for input alone has been run, so Read polls the input
// beside the wake pipe
func openPolled(int) polledInput { return nil }
