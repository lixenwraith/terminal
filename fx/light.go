package fx

import "math"

// fadeLUT is e^(−x) at x = i/64, as far as any light shows.
var fadeLUT [16*64 + 2]float64

func init() {
	for i := range fadeLUT {
		fadeLUT[i] = math.Exp(-float64(i) / 64)
	}
}

// Fade is e^(−x) for the light a pixel loses over a distance, read between two
// of the table's entries: within 4 parts in 100 000, and all of it at no distance.
func Fade(x float64) float64 {
	if !(x > 0) { // NaN too, which min would pass on
		return 1
	}
	x = min(x, 16) * 64
	i := int(x)
	return fadeLUT[i] + (fadeLUT[i+1]-fadeLUT[i])*(x-float64(i))
}

// Gleam is a neon line's light at distance d from its center: a core w wide, spread
// over the pixel's footprint and dimmed by as much, in a faint halo.
func Gleam(d, w, foot float64) float64 {
	we := w + foot
	q := we * we / (we*we + d*d)
	return w/we*q*q + 0.03/(1+4*d*d)
}

func sq(x float64) float64 { return x * x }
