package main

import (
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

// writeSheets creates one comparison image per experiment group (the first character of its ID).
func writeSheets(dir string, names []string) error {
	groups := map[byte][]string{}
	for _, n := range names {
		groups[n[0]] = append(groups[n[0]], n)
	}
	for g, members := range groups {
		if err := writeSheet(filepath.Join(dir, "sheet-"+string(g)+".png"), dir, members); err != nil {
			return err
		}
	}
	return nil
}

// writeSheet stacks captures vertically with experiment names on the left.
func writeSheet(out, dir string, names []string) error {
	const label, gap = 260, 6
	var shots []image.Image
	width, height := 0, 0
	var kept []string
	for _, name := range names {
		f, err := os.Open(filepath.Join(dir, name+".png"))
		if err != nil {
			continue
		}
		img, err := png.Decode(f)
		f.Close()
		if err != nil {
			return err
		}
		shots, kept = append(shots, img), append(kept, name)
		width = max(width, img.Bounds().Dx())
		height += img.Bounds().Dy() + gap
	}
	if len(shots) == 0 {
		// If the group has no captures, remove its comparison sheet from the previous run.
		if err := os.Remove(out); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	sheet := image.NewRGBA(image.Rect(0, 0, label+width, height))
	draw.Draw(sheet, sheet.Bounds(), image.NewUniform(color.RGBA{0x50, 0x50, 0x50, 0xff}), image.Point{}, draw.Src)
	y := 0
	for i, img := range shots {
		b := img.Bounds()
		draw.Draw(sheet, image.Rect(label, y, label+b.Dx(), y+b.Dy()), img, b.Min, draw.Src)
		d := font.Drawer{Dst: sheet, Src: image.White, Face: basicfont.Face7x13, Dot: fixed.P(8, y+b.Dy()/2+5)}
		d.DrawString(kept[i])
		y += b.Dy() + gap
	}
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	if err := png.Encode(f, sheet); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
