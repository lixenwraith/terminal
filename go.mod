module github.com/lixenwraith/terminal

go 1.27.4

// v0.40.0 holds v0.26.0's code, from a tag since deleted, and v0.40.1 was never tagged
retract [v0.40.0, v0.40.1]

require (
	github.com/lixenwraith/color v0.3.0
	golang.org/x/sys v0.51.0
	golang.org/x/term v0.49.0
)
