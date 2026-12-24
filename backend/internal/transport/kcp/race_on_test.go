//go:build race

package kcp

// raceEnabled: the detector slows code down tenfold, so speed says nothing.
const raceEnabled = true
