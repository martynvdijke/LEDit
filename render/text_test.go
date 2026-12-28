package render

import (
	"golang.org/x/image/font"
	"image"
	"image/color"
	"strings"
	"testing"
)

func renderTextBBox(t *testing.T, text string, w, h int, fontSize float64) (image.Rectangle, *image.RGBA) {
	t.Helper()
	ri, err := RenderText(text, w, h, "#000000", "#FFFFFF", fontSize, "../fonts/PixelifySans.ttf")
	if err != nil {
		t.Fatalf("RenderText(%q, %dx%d): %v", text, w, h, err)
	}
	img := decodeRGBA(t, ri.Data)
	bg := color.RGBA{0, 0, 0, 255}
	bbox := image.Rectangle{}
	found := false
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if img.RGBAAt(x, y) != bg {
				if !found {
					bbox = image.Rect(x, y, x+1, y+1)
					found = true
				} else {
					if x < bbox.Min.X {
						bbox.Min.X = x
					}
					if y < bbox.Min.Y {
						bbox.Min.Y = y
					}
					if x+1 > bbox.Max.X {
						bbox.Max.X = x + 1
					}
					if y+1 > bbox.Max.Y {
						bbox.Max.Y = y + 1
					}
				}
			}
		}
	}
	if !found {
		t.Fatalf("RenderText(%q, %dx%d) rendered no visible text", text, w, h)
	}
	return bbox, img
}

func TestRenderTextFitsSmallPanels(t *testing.T) {
	cases := []struct {
		name string
		text string
		w, h int
	}{
		{"64x64 hello", "Hello from LEDit", 64, 64},
		{"128x32 hello", "Hello from LEDit", 128, 32},
		{"64x64 long", "The quick brown fox jumps over the lazy blue dog in the morning", 64, 64},
		{"128x32 long", "The quick brown fox jumps over the lazy blue dog in the morning", 128, 32},
		{"64x64 multiline", "Hello from LEDit\nSecond line here\nThird line here", 64, 64},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			bbox, img := renderTextBBox(t, tc.text, tc.w, tc.h, 32)
			if bbox.Min.X < 1 || bbox.Min.Y < 1 || bbox.Max.X > tc.w-1 || bbox.Max.Y > tc.h-1 {
				t.Fatalf("text bbox %v does not fit inside %dx%d with a margin", bbox, tc.w, tc.h)
			}
			// No ink on the outermost pixels: catches old top-left/side clipping.
			for x := 0; x < tc.w; x++ {
				if _, _, _, a := img.RGBAAt(x, 0).RGBA(); a != 0 && img.RGBAAt(x, 0) != (color.RGBA{0, 0, 0, 255}) {
					t.Fatalf("ink on top edge at x=%d", x)
				}
				if img.RGBAAt(x, tc.h-1) != (color.RGBA{0, 0, 0, 255}) {
					t.Fatalf("ink on bottom edge at x=%d", x)
				}
			}
			for y := 0; y < tc.h; y++ {
				if img.RGBAAt(0, y) != (color.RGBA{0, 0, 0, 255}) || img.RGBAAt(tc.w-1, y) != (color.RGBA{0, 0, 0, 255}) {
					t.Fatalf("ink on side edge at y=%d", y)
				}
			}
			// Text should occupy a meaningful part of the panel, not just a clipped fragment.
			if bbox.Dx() < 8 || bbox.Dy() < 5 {
				t.Fatalf("text too small/clipped: bbox %v", bbox)
			}
		})
	}
}

func TestWordWrapLongWordAndNewlines(t *testing.T) {
	face, err := loadFont("../fonts/PixelifySans.ttf", 12)
	if err != nil {
		t.Fatal(err)
	}
	defer face.Close()
	lines := wordWrap("abcdefghijklmnopqrstuvwxyz", face, 40)
	if len(lines) < 2 {
		t.Fatalf("expected long unbroken word to wrap, got %q", lines)
	}
	for _, line := range lines {
		if fontWidth(face, line) > 40 {
			t.Fatalf("wrapped line %q exceeds width 40: %d", line, fontWidth(face, line))
		}
	}
	multi := wordWrap("first line\nsecond line", face, 200)
	if len(multi) != 2 || multi[0] != "first line" || multi[1] != "second line" {
		t.Fatalf("newlines not preserved: %q", multi)
	}
}

func TestEllipsizeLineFitsWidth(t *testing.T) {
	face, err := loadFont("../fonts/PixelifySans.ttf", 12)
	if err != nil {
		t.Fatal(err)
	}
	defer face.Close()
	got := ellipsizeLine(face, "a very long line that will not fit at all", 60)
	if !strings.HasSuffix(got, "...") {
		t.Fatalf("expected ellipsis suffix, got %q", got)
	}
	if fontWidth(face, got) > 60 {
		t.Fatalf("ellipsized line %q width %d exceeds 60", got, fontWidth(face, got))
	}
}

func fontWidth(face font.Face, s string) int { return font.MeasureString(face, s).Ceil() }
