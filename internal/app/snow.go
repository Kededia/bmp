package app

import (
	"math"
	"math/rand/v2"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
)

// cellsPerFlake is how many screen cells there are for each snowflake.
const cellsPerFlake = 34

// snowStartTicks is how long the snow takes to reach its full thickness.
const snowStartTicks = 40

// snowing reports whether the view has snow. It starts with the first song and
// moves only while one plays, on the spectrum's ticks, so it costs no redraws
// of its own and holds still when paused.
func (m Model) snowing() bool {
	return m.persistedSettings.Snow && m.snowTicks > 0
}

func (m *Model) toggleSnow() {
	m.persistedSettings.Snow = !m.persistedSettings.Snow
	m.settingsDirty = true
	m.settingsGeneration++
}

// snowflakes returns the styled flakes on each row, by column. Far flakes are
// faint and slow, near ones bright and fast. Each flake follows from its number
// and the tick alone, so there is nothing to keep between frames.
func (m Model) snowflakes() []map[int]string {
	style := func(color lipgloss.Color) lipgloss.Style {
		return lipgloss.NewStyle().Foreground(color).Background(m.colors.Background)
	}
	far, middle, near := style(m.colors.Border), style(m.colors.Muted), style(m.colors.Foreground)
	rows := make([]map[int]string, m.height)
	tick := float64(m.snowTicks)
	count := float64(m.width*m.height) / cellsPerFlake * min(1, tick/snowStartTicks)
	for flake := range int(count) {
		random := rand.New(rand.NewPCG(uint64(flake), 0))
		look, speed, sway := far, 0.12, 0.6
		switch depth := random.Float64(); {
		case depth > 0.8:
			look, speed, sway = near, 0.32, 2
		case depth > 0.45:
			look, speed, sway = middle, 0.2, 1.2
		}
		fallen := random.Float64()*float64(m.height) + tick*speed
		pass, y := math.Floor(fallen/float64(m.height)), math.Mod(fallen, float64(m.height))
		// Each fall from the top is in another column.
		column := rand.New(rand.NewPCG(uint64(flake), uint64(pass)+1)).Float64() * float64(m.width)
		x := int(column + sway*math.Sin(tick*0.09+float64(flake)))
		// A small flake sits high, middle or low in its cell, which makes its
		// slow fall smooth.
		glyph := []string{"'", "·", "."}[int(math.Mod(y, 1)*3)]
		if speed > 0.3 {
			glyph = "*"
			if flake%4 == 0 {
				glyph = "❅"
			}
		}
		row := int(y)
		if rows[row] == nil {
			rows[row] = make(map[int]string)
		}
		rows[row][x] = look.Render(glyph)
	}
	return rows
}

// withSnow puts the flakes in the view's empty cells. Bubble Tea writes a
// changed line whole, so lines crossing the cover step over its cells rather
// than blank them, which leaves the cover as drawn.
func (m Model) withSnow(view string) string {
	if !m.snowing() {
		return view
	}
	flakes := m.snowflakes()
	lines := strings.Split(view, "\n")
	style := "" // what was set since the last reset, to set again after a flake
	for row, line := range lines {
		if row >= len(flakes) {
			break
		}
		coverStart, coverEnd := 0, 0
		if render := m.coverRender; render != nil && render.draw != "" && row >= render.row && row < render.row+render.height {
			coverStart, coverEnd = render.column, render.column+render.width
		}
		// A flake needs an empty cell on both sides, to stay off the words.
		blank := make([]bool, 0, m.width+2)
		for _, character := range ansi.Strip(line) {
			empty := character == ' ' || character == '\u2800' // an empty spectrum cell
			for range ansi.StringWidth(string(character)) {
				blank = append(blank, empty)
			}
		}
		var out strings.Builder
		if coverEnd > 0 {
			// The cells stepped over count for nothing in the line's width, and
			// Bubble Tea erases the end of a line it finds short. Blanks written
			// under the text to come make up for them.
			skipped := coverEnd - coverStart
			out.WriteString(strings.Repeat(" ", skipped) + ansi.CursorBackward(skipped))
		}
		column := 0
		var state byte
		for len(line) > 0 {
			sequence, width, size, next := ansi.DecodeSequence(line, state, nil)
			line, state = line[size:], next
			switch {
			case width == 0:
				if sequence == "\x1b[0m" || sequence == "\x1b[m" {
					style = ""
				} else if strings.HasPrefix(sequence, "\x1b[") && strings.HasSuffix(sequence, "m") {
					style += sequence
				}
				out.WriteString(sequence)
			case column >= coverStart && column < coverEnd:
				if column == coverStart {
					out.WriteString(ansi.CursorForward(coverEnd - coverStart))
				}
			case flakes[row][column] != "" && column > 0 && column+1 < len(blank) && blank[column-1] && blank[column] && blank[column+1]:
				out.WriteString(flakes[row][column] + style)
			default:
				out.WriteString(sequence)
			}
			column += width
		}
		lines[row] = out.String()
	}
	return strings.Join(lines, "\n")
}
