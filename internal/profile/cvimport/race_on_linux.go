//go:build linux && race

package cvimport

// The race detector maps far more than any CV needs and stops the process now and then under a cap.
const capMemory = false
