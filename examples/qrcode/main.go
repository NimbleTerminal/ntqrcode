// A host-owned terminal session containing two independent QR components.
package main

import (
	"fmt"
	"os"
	"strings"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	picture "nimbleterminal.dev/ntpicture"
	"nimbleterminal.dev/ntqrcode/examples/internal/demorun"
	"nimbleterminal.dev/ntqrcode/qrcode"
)

var addresses = []string{
	"https://nimbleterminal.com/",
	"https://github.com/NimbleTerminal/ntqrcode",
	"https://example.org/東京?q=☕",
}

type model struct {
	terminal                *picture.TerminalSession
	codes                   [2]*qrcode.Model
	width, height, selected int
	graphics                demorun.Graphics
}

func newModel() *model {
	return newModelWithSession(picture.NewTerminalSession(picture.TerminalOptions{}))
}

func newModelWithSession(session *picture.TerminalSession) *model {
	m := &model{terminal: session, graphics: demorun.NewGraphics()}
	m.codes[0], m.codes[1] = m.newQR(addresses[0]), m.newQR(addresses[1])
	return m
}

func (m *model) newQR(text string) *qrcode.Model {
	code, err := qrcode.Encode(text, qrcode.Options{})
	if err != nil {
		panic(err)
	} // fixed example payloads
	qr, err := qrcode.New(code, qrcode.Config{Session: m.terminal, NextID: picture.NextImageID, SolidCells: m.graphics.Solid})
	if err != nil {
		panic(err)
	}
	return qr
}

// Only the host initiates asynchronous terminal detection.
func (m *model) Init() tea.Cmd { return m.terminal.Init() }

func (m *model) paneWidth() int {
	if m.codes[1] == nil {
		return m.width
	}
	return max(0, (m.width-1)/2)
}

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	cmds := []tea.Cmd{m.terminal.Update(msg)}
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
	case tea.KeyPressMsg:
		switch msg.String() {
		case "q", "ctrl+c":
			for _, qr := range m.codes {
				if qr != nil {
					cmds = append(cmds, qr.Close())
				}
			}
			return m, tea.Sequence(tea.Batch(cmds...), func() tea.Msg { m.terminal.Close(); return tea.Quit() })
		case "g":
			m.graphics.Enabled = !m.graphics.Enabled
		case "n", "space":
			m.selected = (m.selected + 1) % len(addresses)
			code, _ := qrcode.Encode(addresses[m.selected], qrcode.Options{})
			cmds = append(cmds, m.codes[0].SetCode(code))
		case "2":
			if m.codes[1] == nil {
				m.codes[1] = m.newQR(addresses[1])
			} else {
				cmds = append(cmds, m.codes[1].Close())
				m.codes[1] = nil
			}
		}
	}
	protocol, cw, ch, redraw := m.graphics.Update(m.terminal.Snapshot(), msg)
	cmds = append(cmds, redraw)
	w, h := max(0, m.paneWidth()-2), max(0, m.height-6)
	if m.graphics.Resizing() {
		w, h = 0, 0
	} else if m.codes[1] == nil && protocol == tea.ImageProtocolHalfBlocks {
		w, h = m.width, m.height
	}
	for _, qr := range m.codes {
		if qr == nil {
			continue
		}
		cmds = append(cmds, qr.SetImageProtocol(protocol, cw, ch))
		cmds = append(cmds, qr.SetSize(w, h))
		// Broadcast; each component filters its own asynchronous frames.
		cmds = append(cmds, qr.Update(msg))
	}
	return m, tea.Batch(cmds...)
}

func (m *model) View() tea.View {
	if m.width < 12 || m.height < 8 {
		v := tea.NewView("Enlarge terminal")
		v.AltScreen = true
		return v
	}
	inner := m.paneWidth() - 2
	var panes []string
	var images []tea.Image
	for i, qr := range m.codes {
		if qr == nil {
			continue
		}
		content := qr.View()
		// One border column, then heading, top border and QR label.
		images = append(images, qr.TeaImages(1+i*(m.paneWidth()+1), 3)...)
		if m.graphics.Resizing() {
			content = ansi.Truncate("Resizing…", inner, "…")
		} else if qr.Err() != nil {
			content = ansi.Truncate(content, inner, "…")
		} else if m.codes[1] == nil && (lipgloss.Width(content) > inner || lipgloss.Height(content) > m.height-6) {
			// In single-code glyph mode let the QR use the entire pane. Keep
			// controls beside it when there is room, never over the quiet zone.
			if lipgloss.Width(content)+16 <= m.width && m.height >= 4 {
				content = lipgloss.JoinHorizontal(lipgloss.Top, content, "  2 two codes\n  g graphics\n  n change URL\n  q quit")
			}
			v := tea.NewView(content)
			v.AltScreen = true
			return v
		}
		address := addresses[1]
		if i == 0 {
			address = addresses[m.selected]
		}
		lines := fmt.Sprintf("QR %d\n%s\n%s", i+1, content, ansi.Truncate(address, inner, "…"))
		panes = append(panes, lipgloss.NewStyle().Width(m.paneWidth()).Height(m.height-4).
			Border(lipgloss.RoundedBorder()).Render(lines))
	}
	body := panes[0]
	if len(panes) == 2 {
		body = lipgloss.JoinHorizontal(lipgloss.Top, panes[0], " ", panes[1])
	}
	mode := m.graphics.Label(m.terminal.Snapshot())
	heading := ansi.Truncate("ntqrcode · "+mode, m.width, "…")
	hint := ansi.Truncate("n change URL · 2 show/hide second · g graphics · q quit", m.width, "…")
	v := tea.NewView(strings.Join([]string{heading, body, hint}, "\n"))
	v.AltScreen = true
	v.Images = images
	return v
}

func main() {
	if err := demorun.Run(newModel(), "two-codes", "Two QR codes", demorun.Keys{
		Primary: []key.Binding{demorun.Binding("n", "Change URL"), demorun.Binding("2", "Second code"), demorun.Binding("g", "Graphics")},
		More:    []key.Binding{demorun.Binding("q", "Quit")},
	}); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
