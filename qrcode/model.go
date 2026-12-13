package qrcode

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"strings"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"
	picture "nimbleterminal.dev/ntpicture"
)

var ErrDoesNotFit = errors.New("QR code doesn't fit")

// Config uses the host's image-ID allocator, shared with its other pictures.
// NextID must return a fresh, positive 24-bit ID on every call, including
// across components, or an error reported through Model.Err. Images are retired
// on replacement, resize, and Close. ntpicture.NextImageID can be passed directly.
//
// SolidCells makes the glyph fallback fill whole terminal cells with solid
// background color (about 2 columns × 1 row per module on 1:2 cells, four times
// the half-block area) instead of half-block glyphs. Hosts choose it for
// terminals such as Apple Terminal that draw U+2580 from the font, misplacing
// it within the cell. It does not affect image rendering.
type Config struct {
	// Session supplies transport settings from the host-owned terminal connection.
	// The host runs its Init/Update/Close and passes capability and geometry via
	// SetTerminal or SetImageProtocol. Nil retains the default session transport settings.
	Session    *picture.TerminalSession
	NextID     func() (int, error)
	SolidCells bool
}

// Model is a composable Bubble Tea component. Run commands from setters and
// Update. Compose View with TeaImages for Sixel and iTerm2.
// Do not copy a Model. The host must call Close and run its cleanup command
// before removing it. No Init/probe is needed: the host supplies capability
// and cell geometry through SetTerminal or SetImageProtocol.
type Model struct {
	code         *Code
	pic          *picture.Picture
	session      *picture.TerminalSession
	lastID       int
	w, h, cw, ch int
	protocol     tea.ImageProtocol
	solid        bool
	glyph        string
	err          error
	closed       bool
}

func New(code *Code, cfg Config) (*Model, error) {
	if code == nil || len(code.modules) == 0 || cfg.NextID == nil {
		return nil, errors.New("QR component requires a code and the host's image-ID allocator")
	}
	m := &Model{
		code: code, session: cfg.Session, solid: cfg.SolidCells,
		protocol: tea.ImageProtocolHalfBlocks, cw: 8, ch: 16, err: ErrDoesNotFit,
	}
	m.pic = picture.New(picture.Options{
		Session:        cfg.Session,
		ClearOnReplace: true,
		HostGeometry:   true,
		Render:         picture.Config{KittyZ: -1, Fit: picture.FitFill, KittyResolutionFactor: 1},
		NextID: func() (int, error) {
			id, err := cfg.NextID()
			if err != nil {
				return 0, err
			}
			if id <= 0 || id >= 1<<24 || id == m.lastID {
				return 0, errors.New("QR image allocator must return fresh positive 24-bit IDs")
			}
			m.lastID = id
			return id, nil
		},
	})
	return m, nil
}

// SetCode replaces content. Nil clears it. Encode errors can be handled before
// changing the displayed content. A failed fit never leaves the old QR visible.
func (m *Model) SetCode(code *Code) tea.Cmd {
	if m.closed || code == m.code {
		return nil
	}
	m.code = code
	return m.layout()
}

func (m *Model) SetSize(width, height int) tea.Cmd {
	width, height = max(0, width), max(0, height)
	if m.closed || (m.w == width && m.h == height) {
		return nil
	}
	m.w, m.h = width, height
	return m.layout()
}

// SetTerminal consumes the host's graphics choice and cell pixel dimensions.
// The host must pass true only after affirmative capability detection.
// This decision is authoritative; no process-global capability is consulted.
// The default geometry is 8x16 until the host supplies its measured size.
// Glyphs use half-blocks or smaller Unicode sextants to approximate square modules
// (longer side at most 9/8 of the shorter). Kitty pixels remain exactly square.
func (m *Model) SetTerminal(kitty bool, cellWidth, cellHeight int) tea.Cmd {
	protocol := tea.ImageProtocolHalfBlocks
	if kitty {
		protocol = tea.ImageProtocolKitty
	}
	return m.SetImageProtocol(protocol, cellWidth, cellHeight)
}

// SetImageProtocol applies the host's detected protocol and cell geometry.
// For Sixel and iTerm2 use the cell size of Bubble Tea's image renderer and
// include TeaImages in every view. Auto and unknown values use the glyph path.
// This method never probes or changes the shared terminal session.
func (m *Model) SetImageProtocol(protocol tea.ImageProtocol, cellWidth, cellHeight int) tea.Cmd {
	switch protocol {
	case tea.ImageProtocolKitty, tea.ImageProtocolSixel, tea.ImageProtocolITerm2:
	default:
		protocol = tea.ImageProtocolHalfBlocks
	}
	if m.closed || (m.protocol == protocol && m.cw == cellWidth && m.ch == cellHeight) {
		return nil
	}
	m.protocol, m.cw, m.ch = protocol, cellWidth, cellHeight
	return m.layout()
}

// Update accepts frames from the host event loop. Geometry is laid out before
// touching picture, so a cell-size reply cannot trigger a filtered QR resize.
func (m *Model) Update(msg tea.Msg) tea.Cmd {
	if m.closed {
		return nil
	}
	switch v := msg.(type) {
	case uv.CellSizeEvent:
		// Hosts with explicit sessions supply geometry through the setters.
		// Never let Picture resize the old raster before QR has rebuilt its modules.
		if m.session != nil || v.Width <= 0 || v.Height <= 0 {
			return nil
		}
		return m.SetImageProtocol(m.protocol, v.Width, v.Height)
	}
	// HostGeometry keeps terminal events out of Picture. Continue draining its
	// cancelled jobs even while showing custom glyphs or a layout error.
	return m.pic.Update(msg)
}

// Err reports layout, allocation, or asynchronous rendering failures.
// Insufficient space wraps ErrDoesNotFit. View never returns a partial QR.
func (m *Model) Err() error {
	if m.err != nil {
		return m.err
	}
	return m.pic.Status().Err
}

func (m *Model) View() string {
	if m.closed || m.code == nil {
		return ""
	}
	if err := m.Err(); err != nil {
		return err.Error()
	}
	if m.protocol != tea.ImageProtocolHalfBlocks {
		view := m.pic.View()
		if view == "" {
			return "Preparing QR…"
		}
		return view
	}
	return m.glyph
}

// TeaImages returns the Sixel or iTerm2 overlay at the cell origin of View.
// Append it to tea.View.Images on every render, leaving the entire rectangle
// visible and a spare screen row below Sixel images. Other modes return nil.
func (m *Model) TeaImages(x, y int) []tea.Image {
	if m.closed || m.code == nil || m.Err() != nil || x < 0 || y < 0 ||
		(m.protocol != tea.ImageProtocolSixel && m.protocol != tea.ImageProtocolITerm2) {
		return nil
	}
	return m.pic.TeaImages(x, y)
}

// Close clears pending frames and returns ntpicture's ID-specific delete
// command (including its tmux handling). It is idempotent.
func (m *Model) Close() tea.Cmd {
	m.closed, m.glyph = true, ""
	return m.pic.Close()
}

func (m *Model) layout() tea.Cmd {
	// Clear explicitly on failed fit, empty content, or a glyph transition.
	// Successful image layouts replace image and geometry atomically in Submit.
	m.err, m.glyph = nil, ""
	if m.code == nil {
		return m.pic.SetImage(nil)
	}
	if len(m.code.modules) == 0 {
		m.err = errors.New("no QR code")
		return m.pic.SetImage(nil)
	}
	if m.cw < 1 || m.ch < 1 || m.cw > 256 || m.ch > 256 {
		m.err = errors.New("QR cell dimensions must be 1..256 pixels")
		return m.pic.SetImage(nil)
	}
	n := len(m.code.modules)
	if m.protocol == tea.ImageProtocolHalfBlocks {
		x, y := moduleScale(2*m.cw, m.ch)
		if m.solid {
			x, y = moduleScale(m.cw, m.ch)
			y *= 2
		}
		cols, rows := n*x, (n*y+1)/2
		// Prefer widely supported half-blocks. Only try the finer 2×3
		// grid if it saves space and the original layout cannot fit.
		sextants := false
		if !m.solid && !m.fitsGlyphs(cols, rows) {
			// Multiply both physical dimensions by six to stay integral.
			sx, sy := moduleScale(3*m.cw, 2*m.ch)
			w, h := (n*sx+1)/2, (n*sy+2)/3
			if w <= cols && h <= rows {
				x, y, cols, rows, sextants = sx, sy, w, h, true
			}
		}
		switch {
		case !m.fitsGlyphs(cols, rows):
			m.err = fmt.Errorf("need %d×%d cells, have %d×%d: %w", cols, rows, m.w, m.h, ErrDoesNotFit)
		case sextants:
			m.glyph = sextantBlocks(m.code.modules, x, y)
		default:
			m.glyph = halfBlocks(m.code.modules, x, y, m.solid)
		}
		return m.pic.SetImage(nil)
	}
	// Bound allocation, cell multiplication, and Kitty's diacritic grid.
	cols, rows := min(m.w, 256, MaxImageEdge/m.cw), min(m.h, 256, MaxImageEdge/m.ch)
	mode := picture.PictureKitty
	height := rows * m.ch
	minHeight := n
	if m.protocol == tea.ImageProtocolSixel || m.protocol == tea.ImageProtocolITerm2 {
		mode = picture.PictureTeaImage
	}
	if m.protocol == tea.ImageProtocolSixel {
		// Bubble Tea discards the last incomplete six-pixel band. Only white
		// padding beyond the quiet zone may fall in that band.
		height -= height % 6
		minHeight = (n + 5) / 6 * 6
	}
	scale := min(8, cols*m.cw/n, height/n)
	if scale < 1 {
		m.err = fmt.Errorf("%w: needs at least %d × %d pixels including the quiet zone", ErrDoesNotFit, n, minHeight)
		return m.pic.SetImage(nil)
	}
	src, err := m.code.Image(scale)
	if err != nil {
		m.err = err
		return m.pic.SetImage(nil)
	}
	side := n * scale
	height = side
	if m.protocol == tea.ImageProtocolSixel {
		height = (side + 5) / 6 * 6
	}
	cols, rows = (side+m.cw-1)/m.cw, (height+m.ch-1)/m.ch
	// FitFill + transparent Background + EXACT target-sized source bypasses
	// ntpicture's CatmullRom scaler. The source itself
	// is opaque white. ResolutionFactor must stay 1. Decoder tests inspect
	// the actual wire output for all three protocols.
	out := image.NewRGBA(image.Rect(0, 0, cols*m.cw, rows*m.ch))
	draw.Draw(out, out.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(out, src.Bounds(), src, image.Point{}, draw.Src)
	// Each raster is newly allocated and never mutated after submission.
	return m.pic.Submit(picture.Frame{
		Image: out, Cols: cols, Rows: rows,
		Mode: mode, CellWidth: m.cw, CellHeight: m.ch,
		Exact: true, Immutable: true,
	})
}

func gcd(a, b int) int {
	for b != 0 {
		a, b = b, a%b
	}
	return a
}

func (m *Model) fitsGlyphs(cols, rows int) bool {
	return cols <= m.w && rows <= m.h && cols <= 65536/rows
}

// moduleScale finds the smallest rectangle of subcells whose physical
// sides differ by at most 9/8. The exact ratio is always a valid bound.
func moduleScale(w, h int) (int, int) {
	g := gcd(w, h)
	for x := 1; x < h/g; x++ {
		y := max(1, (w*x+h/2)/h)
		if 8*max(w*x, h*y) <= 9*min(w*x, h*y) {
			return x, y
		}
	}
	return h / g, w / g
}

// Unicode numbers sextants left to right, top to bottom. The code point
// range omits the empty, left, right, and full blocks already in Unicode.
func sextant(mask int) rune {
	switch mask {
	case 0:
		return ' '
	case 21:
		return '▌'
	case 42:
		return '▐'
	case 63:
		return '█'
	}
	if mask > 42 {
		mask--
	}
	if mask > 21 {
		mask--
	}
	return rune(0x1fb00 + mask - 1)
}

func sextantBlocks(matrix [][]bool, sx, sy int) string {
	w, h := len(matrix)*sx, len(matrix)*sy
	var out strings.Builder
	for y := 0; y < h; y += 3 {
		if y > 0 {
			out.WriteByte('\n')
		}
		out.WriteString("\x1b[38;2;0;0;0;48;2;255;255;255m")
		for x := 0; x < w; x += 2 {
			mask := 0
			for bit := range 6 {
				px, py := x+bit%2, y+bit/2
				if px < w && py < h && matrix[py/sy][px/sx] {
					mask |= 1 << bit
				}
			}
			out.WriteRune(sextant(mask))
		}
		out.WriteString("\x1b[0m")
	}
	return out.String()
}

// halfBlocks maps modules directly to explicit black/white foreground AND
// background. The unused bottom half-row is white, never terminal-default.
// With solid, sy is even so foreground equals background in every cell and a
// space replaces the glyph, leaving nothing for a font to misplace.
func halfBlocks(matrix [][]bool, sx, sy int, solid bool) string {
	n := len(matrix)
	var out strings.Builder
	for y := 0; y < n*sy; y += 2 {
		if y > 0 {
			out.WriteByte('\n')
		}
		last := -1
		for x := range n * sx {
			top := matrix[y/sy][x/sx]
			bottom := y+1 < n*sy && matrix[(y+1)/sy][x/sx]
			fg, bg := 255, 255
			if top {
				fg = 0
			}
			if bottom {
				bg = 0
			}
			key := fg*256 + bg
			if key != last {
				fmt.Fprintf(&out, "\x1b[38;2;%d;%d;%d;48;2;%d;%d;%dm", fg, fg, fg, bg, bg, bg)
				last = key
			}
			if solid {
				out.WriteByte(' ')
			} else {
				out.WriteRune('▀')
			}
		}
		out.WriteString("\x1b[0m")
	}
	return out.String()
}
