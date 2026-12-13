package demorun

import (
	"fmt"
	"os"
	"time"

	tea "charm.land/bubbletea/v2"
	picture "nimbleterminal.dev/ntpicture"
)

// Graphics keeps the demos' display choice separate from terminal detection.
type Graphics struct {
	Enabled, Solid bool
	forceSolid     bool
	renderer       tea.ImageSupportMsg
	protocol       tea.ImageProtocol
	window         tea.WindowSizeMsg
	pending        *resizeDone
}

func NewGraphics() Graphics {
	force := os.Getenv("NTCHARTS_QRCODE_SOLID") == "1"
	return Graphics{
		Enabled:    true,
		Solid:      force || os.Getenv("TERM_PROGRAM") == "Apple_Terminal",
		forceSolid: force,
		protocol:   tea.ImageProtocolHalfBlocks,
	}
}

// Each timer has a distinct token, even if a drag returns to the same size.
type resizeDone struct{ size tea.WindowSizeMsg }

// Resizing reports when Sixel overlays should be left out of the view.
func (g *Graphics) Resizing() bool { return g.pending != nil }

// Update runs after TerminalSession.Update. Sixel is painted directly into
// the terminal. Keep intermediate resize frames free of images, then have
// Bubble Tea repaint the alternate screen at the final size.
func (g *Graphics) Update(state picture.TerminalState, msg tea.Msg) (tea.ImageProtocol, int, int, tea.Cmd) {
	changed := false
	switch v := msg.(type) {
	case tea.WindowSizeMsg:
		changed = g.window != v
		g.window = v
	case tea.ImageSupportMsg:
		changed = g.renderer != v
		g.renderer = v
	}
	previous := g.protocol
	protocol, cw, ch := g.selectProtocol(state)
	var cmd tea.Cmd
	switch {
	case protocol != tea.ImageProtocolSixel:
		g.pending = nil
	case changed && previous == tea.ImageProtocolSixel:
		done := &resizeDone{g.window}
		g.pending = done
		cmd = tea.Tick(250*time.Millisecond, func(time.Time) tea.Msg { return done })
	case g.pending != nil && msg == g.pending:
		g.pending = nil
		cmd = tea.ClearScreen
	}
	return protocol, cw, ch, cmd
}

// Bubble Tea chooses the View.Images transport. Match its raster even when the
// session also has a more recent direct cell-size report.
func (g *Graphics) selectProtocol(state picture.TerminalState) (tea.ImageProtocol, int, int) {
	g.protocol = tea.ImageProtocolHalfBlocks
	cw, ch := state.CellPixelWidth, state.CellPixelHeight
	if !g.Enabled {
		return g.protocol, cw, ch
	}
	canOverlay := !g.forceSolid && g.renderer.Protocol == state.ImageProtocol &&
		g.renderer.CellWidth > 0 && g.renderer.CellHeight > 0
	mode := state.PreferredMode(canOverlay)
	// tmux can draw Sixel itself even when an outer terminal answered the
	// Kitty probe. Prefer the confirmed native path over passthrough.
	if canOverlay && state.TmuxPassthrough && state.ImageProtocol == tea.ImageProtocolSixel {
		mode = picture.PictureTeaImage
	}
	switch mode {
	case picture.PictureTeaImage:
		g.protocol = state.ImageProtocol
		return g.protocol, g.renderer.CellWidth, g.renderer.CellHeight
	case picture.PictureKitty:
		g.protocol = tea.ImageProtocolKitty
	}
	return g.protocol, cw, ch
}

func (g Graphics) Label(state picture.TerminalState) string {
	switch g.protocol {
	case tea.ImageProtocolHalfBlocks:
		mode := "glyph"
		if g.Solid {
			mode = "solid cells"
		}
		return fmt.Sprintf("%s · %d×%d px/cell", mode, state.CellPixelWidth, state.CellPixelHeight)
	case tea.ImageProtocolITerm2:
		return "iTerm2"
	default:
		return g.protocol.String()
	}
}
