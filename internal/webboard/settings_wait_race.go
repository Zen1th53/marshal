//go:build race

package webboard

// The race detector makes a read several times slower.
const raceSlowdown = 10
