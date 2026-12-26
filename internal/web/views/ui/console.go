package ui

import (
	"fmt"
	"math"
	"strings"
)

// Point is a day of a course: its label and its value as text, and the value itself.
type Point struct {
	Label, Text string
	Value       int
}

// Bar is a day of a chart with two parts: what went well and what did not.
type Bar struct {
	Label, Text string // of the day; what stands in the tooltip
	Good, Bad   int
}

// Size of a course. It is stretched to the width of its place, so only the proportions of the height count.
const (
	courseW = 120.0
	courseH = 36.0
	courseP = 3.0 // room for the line at the top and the bottom
)

// line returns the path of a course and the area below it. The lowest value stands on the ground: a course from 98 to
// 100 is flat, not a cliff.
func line(list []Point) (path, area string) {
	top := 0
	for _, p := range list {
		top = max(top, p.Value)
	}
	var b strings.Builder
	for i, p := range list {
		cmd := "L"
		if i == 0 {
			cmd = "M"
		}
		fmt.Fprintf(&b, "%s%s %s", cmd, num(at(i, len(list))), num(height(p.Value, top)))
	}
	path = b.String()
	return path, path + "L" + num(courseW) + " " + num(courseH) + "L0 " + num(courseH) + "Z"
}

func at(i, n int) float64 {
	if n < 2 {
		return 0
	}
	return courseW * float64(i) / float64(n-1)
}

func height(v, top int) float64 {
	if top == 0 {
		return courseH - courseP
	}
	return courseH - courseP - (courseH-2*courseP)*float64(max(v, 0))/float64(top)
}

func num(f float64) string {
	return strings.TrimSuffix(fmt.Sprintf("%.1f", math.Round(f*10)/10), ".0")
}

// slot is where the pointer meets the day i of n: x and width.
func slot(i, n int) (x, w string) {
	step := courseW / float64(max(n, 1))
	return num(step * float64(i)), num(step)
}

// Size of a chart of bars; one day is barStep wide, whatever their number.
const (
	barStep = 10.0
	barW    = 6.4
	barH    = 100.0
	barGap  = 1.6
)

type column struct {
	x                        string
	goodY, goodH, badY, badH string
	good, bad                bool
}

// columns stacks the good part on the ground and the bad one above it, with a gap between them.
func columns(list []Bar) []column {
	top := 1
	for _, b := range list {
		top = max(top, b.Good+b.Bad)
	}
	out := make([]column, len(list))
	for i, b := range list {
		g, d := (barH-barGap)*float64(b.Good)/float64(top), (barH-barGap)*float64(b.Bad)/float64(top)
		if b.Good > 0 {
			g = max(g, 1.5)
		}
		if b.Bad > 0 {
			d = max(d, 1.5)
		}
		gap := 0.0
		if b.Good > 0 && b.Bad > 0 {
			gap = barGap
		}
		out[i] = column{x: num(barStep*float64(i) + (barStep-barW)/2), good: b.Good > 0, bad: b.Bad > 0,
			goodY: num(barH - g), goodH: num(g), badY: num(max(barH-g-gap-d, 0)), badH: num(d)}
	}
	return out
}

func peak(list []Bar) int {
	top := 0
	for _, b := range list {
		top = max(top, b.Good+b.Bad)
	}
	return top
}
