// Command lxt-guard is the guard of a program over liblxt, which lxt_guard starts by
// its path: a library's own binary is the program that loaded it
package main

import (
	"fmt"
	"os"

	_ "github.com/lixenwraith/terminal" // whose init is the guard, where a program started it as one
)

func main() {
	fmt.Fprintln(os.Stderr, "lxt-guard: a program starts it, by lxt_guard")
	os.Exit(2)
}
