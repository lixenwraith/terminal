module github.com/lixenwraith/terminal/window

go 1.27.4

// v0.40.0 holds v0.26.0's code, from a tag since deleted, and v0.40.1 this retraction
retract [v0.40.0, v0.40.1]

require (
	github.com/ebitengine/purego v0.11.3
	github.com/lixenwraith/color v0.2.1
	github.com/lixenwraith/terminal v0.34.0
	golang.org/x/sys v0.51.0
)

require golang.org/x/term v0.49.0 // indirect
