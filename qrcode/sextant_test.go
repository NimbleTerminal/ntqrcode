package qrcode

import (
	"errors"
	"image"
	"image/draw"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
	"github.com/makiuchi-d/gozxing"
	decoder "github.com/makiuchi-d/gozxing/qrcode"
)

func TestSextantFallback(t *testing.T) {
	const payload = "https://nimbleterminal.com/"
	m := component(t, payload, ids())
	run(m.SetTerminal(false, 7, 17), m)
	for _, box := range [][2]int{{55, 25}, {56, 24}} {
		run(m.SetSize(box[0], box[1]), m)
		if !errors.Is(m.Err(), ErrDoesNotFit) {
			t.Fatal("partial compact QR")
		}
	}
	run(m.SetSize(56, 25), m)
	rows := strings.Split(m.View(), "\n")
	if len(rows) != 25 {
		t.Fatalf("got %d rows: %v", len(rows), m.Err())
	}
	// Reconstruct a 7×17 cell as 42×102 pixels so all six subcells
	// have integral dimensions. Decode independently of the module matrix.
	img := image.NewGray(image.Rect(0, 0, 56*42, 25*102))
	draw.Draw(img, img.Bounds(), image.White, image.Point{}, draw.Src)
	for y, row := range rows {
		if ansi.StringWidth(row) != 56 || !strings.HasPrefix(row, "\x1b[38;2;0;0;0;48;2;255;255;255m") || !strings.HasSuffix(row, "\x1b[0m") {
			t.Fatalf("bad row %d", y)
		}
		for x, r := range []rune(ansi.Strip(row)) {
			var bits int
			switch r {
			case ' ':
				continue
			case '▌':
				bits = 0b010101
			case '▐':
				bits = 0b101010
			case '█':
				bits = 63
			default:
				if r < 0x1fb00 || r > 0x1fb3b {
					t.Fatalf("unexpected rune %U", r)
				}
				bits = int(r-0x1fb00) + 1
				if bits >= 21 {
					bits++
				}
				if bits >= 42 {
					bits++
				}
			}
			for bit := range 6 {
				if bits&(1<<bit) == 0 {
					continue
				}
				left, top := x*42+(bit%2)*21, y*102+(bit/2)*34
				draw.Draw(img, image.Rect(left, top, left+21, top+34), image.Black, image.Point{}, draw.Src)
			}
		}
	}
	for y := range img.Rect.Dy() {
		for x := range img.Rect.Dx() {
			black := x < 37*63 && y < 37*68 && m.code.modules[y/68][x/63]
			if black != (img.GrayAt(x, y).Y == 0) {
				t.Fatalf("wrong pixel at %d,%d", x, y)
			}
		}
	}
	bitmap, err := gozxing.NewBinaryBitmapFromImage(img)
	if err != nil {
		t.Fatal(err)
	}
	result, err := decoder.NewQRCodeReader().Decode(bitmap, nil)
	if err != nil || result.GetText() != payload {
		t.Fatalf("decode: %v", err)
	}
	run(m.SetSize(148, 56), m)
	if !strings.Contains(m.View(), "▀") {
		t.Fatal("lost half-block rendering when it fits")
	}
}
