// Package atlas loads and checks sprite sheets: one image and named source rectangles in it.
package atlas

import (
	"errors"
	"fmt"
	"image"
	"io"
	"slices"

	"github.com/hajimehoshi/ebiten/v2"
)

// Entry is one named source rectangle on a sprite sheet, in the sheet image's pixels.
type Entry struct {
	Name string
	Rect image.Rectangle
}

// AtlasParser reads a sheet description in some format and returns its entries; ParseTextureAtlasXML is one, and a client can write its own for any other format.
type AtlasParser func(r io.Reader) ([]Entry, error)

// Atlas is a sprite sheet: one image and named source rectangles in it, checked once when it is built. It knows no file format: entries come from the caller, a parser or GridEntries. Lookups do not allocate.
type Atlas struct {
	img   *ebiten.Image
	rects map[string]image.Rectangle
	names []string
}

// NewAtlas checks entries against img and builds the Atlas: it fails on a nil image, no entries, an empty name, a duplicate name, or a rectangle that is empty or not wholly inside the image.
func NewAtlas(img *ebiten.Image, entries []Entry) (*Atlas, error) {
	if img == nil {
		return nil, errors.New("render: atlas image is nil")
	}
	if len(entries) == 0 {
		return nil, errors.New("render: atlas has no sprites")
	}
	b := img.Bounds()
	a := &Atlas{img: img, rects: make(map[string]image.Rectangle, len(entries)), names: make([]string, 0, len(entries))}
	for _, e := range entries {
		switch {
		case e.Name == "":
			return nil, errors.New("render: atlas sprite with an empty name")
		case e.Rect.Empty():
			return nil, fmt.Errorf("render: atlas sprite %q has an empty rectangle %v", e.Name, e.Rect)
		case !e.Rect.In(b):
			return nil, fmt.Errorf("render: atlas sprite %q rectangle %v is outside the image %v", e.Name, e.Rect, b)
		}
		if _, dup := a.rects[e.Name]; dup {
			return nil, fmt.Errorf("render: atlas sprite %q appears twice", e.Name)
		}
		a.rects[e.Name] = e.Rect
		a.names = append(a.names, e.Name)
	}
	slices.Sort(a.names)
	return a, nil
}

// LoadAtlas reads a sheet description from r with parse and builds the Atlas over img, as NewAtlas does.
func LoadAtlas(img *ebiten.Image, r io.Reader, parse AtlasParser) (*Atlas, error) {
	if parse == nil {
		return nil, errors.New("render: LoadAtlas parser is nil")
	}
	entries, err := parse(r)
	if err != nil {
		return nil, err
	}
	return NewAtlas(img, entries)
}

// GridEntries returns entries for a sheet laid out as a regular grid of cols by rows cells, each cellW by cellH pixels from the image's origin, row by row; name gives each cell's name from its column and row. It fails on a non-positive size or count, or a nil name.
func GridEntries(cellW, cellH, cols, rows int, name func(col, row int) string) ([]Entry, error) {
	if cellW <= 0 || cellH <= 0 || cols <= 0 || rows <= 0 {
		return nil, fmt.Errorf("render: GridEntries cell %d by %d, %d by %d cells: all must be > 0", cellW, cellH, cols, rows)
	}
	if name == nil {
		return nil, errors.New("render: GridEntries name is nil")
	}
	entries := make([]Entry, 0, cols*rows)
	for r := range rows {
		for c := range cols {
			entries = append(entries, Entry{Name: name(c, r), Rect: image.Rect(c*cellW, r*cellH, (c+1)*cellW, (r+1)*cellH)})
		}
	}
	return entries, nil
}

// Image returns the sheet's image.
func (a *Atlas) Image() *ebiten.Image { return a.img }

// Rect returns the source rectangle of the sprite called name; false if there is none.
func (a *Atlas) Rect(name string) (image.Rectangle, bool) {
	r, ok := a.rects[name]
	return r, ok
}

// Get returns the sheet's image and the sprite's source rectangle, ready for Sprite.Image and Sprite.Src or an image hook; a nil image if there is no sprite called name.
func (a *Atlas) Get(name string) (*ebiten.Image, image.Rectangle) {
	r, ok := a.rects[name]
	if !ok {
		return nil, image.Rectangle{}
	}
	return a.img, r
}

// Len returns how many sprites the sheet holds.
func (a *Atlas) Len() int { return len(a.names) }

// Names returns a new slice of the sprites' names, sorted, for tools.
func (a *Atlas) Names() []string { return slices.Clone(a.names) }
