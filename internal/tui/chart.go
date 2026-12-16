package tui

import (
	"fmt"
	"math"
	"slices"
	"strings"

	"px/internal/state"
)

// fmtBytes formats a byte count the way amdtop shows traffic values.
func fmtBytes(b uint64) string {
	const (
		TB = 1 << 40
		GB = 1 << 30
		MB = 1 << 20
	)
	switch {
	case b >= TB:
		return fmt.Sprintf("%.2fTB", float64(b)/float64(TB))
	case b >= GB:
		return fmt.Sprintf("%.1fGB", float64(b)/float64(GB))
	case b >= MB:
		return fmt.Sprintf("%.0fMB", float64(b)/float64(MB))
	default:
		return fmt.Sprintf("%dB", b)
	}
}

// fmtRate formats a throughput value in bytes per second and returns the
// number and the unit with kilobytes as the smallest unit.
func fmtRate(b float64) (string, string) {
	const (
		TB = 1 << 40
		GB = 1 << 30
		MB = 1 << 20
		KB = 1 << 10
	)
	switch {
	case b >= TB:
		return fmt.Sprintf("%.2f", b/TB), "TB"
	case b >= GB:
		return fmt.Sprintf("%.1f", b/GB), "GB"
	case b >= MB:
		return fmt.Sprintf("%.0f", b/MB), "MB"
	case b >= 10*KB:
		return fmt.Sprintf("%.0f", b/KB), "KB"
	default:
		return fmt.Sprintf("%.1f", b/KB), "KB"
	}
}

// brailleBase is the first code point of the braille pattern block. One cell
// sets its dots by adding bit masks to it.
const brailleBase = 0x2800

// brailleRows and blockRows are the vertical positions one cell holds, four dot
// rows for braille and two half rows for block. A bar fills the bottom
// positions of a cell before the ones above them.
const (
	brailleRows = 4
	blockRows   = 2
)

// brailleSamplesPerCell and blockSamplesPerCell are the sample columns one cell
// carries, two for braille and one for block.
const (
	blockSamplesPerCell   = 1
	brailleSamplesPerCell = 2
)

// brailleLeft and brailleRight list the dot bits one column lights per fill
// level, level counting the rows a bar covers from the bottom of the column.
// The left column runs dots 1, 2, 3 and 7 from the top down, the right column
// dots 4, 5, 6 and 8, so the bottom dot of a column is 0x40 on the left and
// 0x80 on the right. Every entry is a run of dots standing on the bottom of the
// cell, so no glyph these two tables produce can leave an empty position under
// a lit one.
var (
	brailleLeft  = [brailleRows + 1]rune{0x00, 0x40, 0x44, 0x46, 0x47}
	brailleRight = [brailleRows + 1]rune{0x00, 0x80, 0xA0, 0xB0, 0xB8}
)

// miniChart renders one history chart. Block draws one sample and two vertical
// positions per cell, braille two samples and four dot positions per cell.
// maxVal sets the scale the bars are measured against.
func miniChart(data []float64, width, height int, symbols string, maxVal float64) string {
	if len(data) == 0 || width <= 0 || height <= 0 || maxVal <= 0 {
		return ""
	}
	perCell := cellSamples(symbols)
	visible := visibleSamples(data, width*perCell)
	fills := fillHeights(visible, maxVal, width*perCell, height*perCell)
	if perCell == brailleSamplesPerCell {
		return brailleChart(fills, width, height)
	}
	return blockChart(fills, width, height)
}

// chartPeak returns the scale one chart of this width asks for, the percentile
// sample of the window rounded up to a readable value.
func chartPeak(data []float64, width int, symbols string) float64 {
	return roundScale(percentile(visibleSamples(data, width*cellSamples(symbols)), scaleRank))
}

// percentile returns the sample at the given rank of a series, a rank of 1
// taking the largest one and a series shorter than one sample returning 0.
func percentile(data []float64, rank float64) float64 {
	if len(data) == 0 {
		return 0
	}
	sorted := append([]float64(nil), data...)
	slices.Sort(sorted)
	return sorted[max(int(math.Ceil(rank*float64(len(sorted))))-1, 0)]
}

// roundScale rounds one throughput value up to a readable step and never below
// two kilobytes per second.
func roundScale(value float64) float64 {
	value = max(value, 1024.0)
	pow := math.Pow(10, math.Ceil(math.Log10(value))-1)
	return math.Ceil(value/pow) * pow
}

// smoothScale moves a chart scale toward the target scale by a fraction of the
// remaining gap each frame. The lag is what keeps one spike from
// pinning the scale while it stays inside the window, and the first frame takes
// the peak as it is so the chart is never drawn against a scale below the data.
func smoothScale(current, peak float64) float64 {
	if current <= 0 {
		return peak
	}
	return current + (peak-current)*scaleRate
}

// cellSamples is the number of sample columns one cell of a chart carries.
func cellSamples(symbols string) int {
	if symbols == state.ChartBraille {
		return brailleSamplesPerCell
	}
	return blockSamplesPerCell
}

// visibleSamples keeps the newest samples a chart of the given column count
// draws.
func visibleSamples(data []float64, cols int) []float64 {
	if len(data) <= cols {
		return data
	}
	return data[len(data)-cols:]
}

// recentRate averages the last second of samples, so the rate label does not
// jump on the sampling step of a quarter of a second.
func recentRate(data []float64) float64 {
	n := min(len(data), rateSamples)
	if n == 0 {
		return 0
	}
	sum := 0.0
	for _, v := range data[len(data)-n:] {
		sum += v
	}
	return sum / float64(n)
}

// fillHeights returns how many vertical positions of the cell grid one sample
// column covers, counted from the bottom row of the grid. Samples shorter than
// the column count sit at the right end of the grid.
func fillHeights(data []float64, maxVal float64, cols, gridRows int) []int {
	fills := make([]int, cols)
	n := min(len(data), cols)
	for x := range n {
		v := max(0, math.Min(maxVal, data[len(data)-n+x]))
		fills[cols-n+x] = int(math.Round(v / maxVal * float64(gridRows)))
	}
	return fills
}

// cellLevel returns how many vertical positions one cell covers, a cell taking
// its bottom positions first.
func cellLevel(fill, cellFromBottom, rows int) int {
	return max(0, min(fill-cellFromBottom*rows, rows))
}

// brailleChart draws one cell per two sample columns, the left column carrying
// one sample and the right column the next. A cell takes its glyph from the two
// fill levels, so a column of dots always stands on the bottom of its cell.
func brailleChart(fills []int, width, height int) string {
	var sb strings.Builder
	for row := range height {
		fromBottom := height - 1 - row
		for col := range width {
			left := brailleLeft[cellLevel(fills[col*2], fromBottom, brailleRows)]
			right := brailleRight[cellLevel(fills[col*2+1], fromBottom, brailleRows)]
			sb.WriteRune(brailleBase + left + right)
		}
		if row < height-1 {
			sb.WriteRune('\n')
		}
	}
	return sb.String()
}

// blockChart draws one cell per sample column, the bottom half of a cell
// filling before the top one.
func blockChart(fills []int, width, height int) string {
	var sb strings.Builder
	for row := range height {
		fromBottom := height - 1 - row
		for col := range width {
			switch cellLevel(fills[col], fromBottom, blockRows) {
			case blockRows:
				sb.WriteRune('\u2588')
			case 1:
				sb.WriteRune('\u2584')
			default:
				sb.WriteRune(' ')
			}
		}
		if row < height-1 {
			sb.WriteRune('\n')
		}
	}
	return sb.String()
}

// gradientBar renders a gauge bar filled to ratio with a green to yellow
// to red ramp over the filled part.
func gradientBar(ratio float64, width int) string {
	if width <= 0 {
		return ""
	}
	ratio = max(0, min(1, ratio))
	filled := int(ratio*float64(width) + 0.5)
	var sb strings.Builder
	for i := range width {
		if i < filled {
			sb.WriteString("\x1b[38;2;")
			sb.WriteString(rampRGB(float64(i) / float64(max(width-1, 1))))
			sb.WriteString("m█")
		} else {
			sb.WriteString("\x1b[90m░")
		}
	}
	sb.WriteString("\x1b[0m")
	return sb.String()
}

// rampRGB interpolates one gauge color across the green yellow red ramp.
func rampRGB(t float64) string {
	green := [3]int{166, 218, 149}
	yellow := [3]int{238, 212, 159}
	red := [3]int{237, 135, 150}
	from, to := green, yellow
	if t > 0.5 {
		from, to = yellow, red
		t = (t - 0.5) * 2
	} else {
		t *= 2
	}
	return fmt.Sprintf("%d;%d;%d",
		from[0]+int(float64(to[0]-from[0])*t),
		from[1]+int(float64(to[1]-from[1])*t),
		from[2]+int(float64(to[2]-from[2])*t))
}

// rateSamples is the number of samples the rate label averages.
const rateSamples = 4

// scaleRate is the fraction of the gap a chart scale closes toward the target
// scale in one frame.
const scaleRate = 0.3

// scaleRank is the rank of the sample that sets the chart scale. Samples above
// that rank stay out of the scale, so one burst cannot flatten the rest.
const scaleRank = 0.95
