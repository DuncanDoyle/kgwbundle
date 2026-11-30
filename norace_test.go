//go:build !race

package kgwbundle

// raceEnabled reports a -race build, whose shadow memory distorts heap measurements.
const raceEnabled = false
