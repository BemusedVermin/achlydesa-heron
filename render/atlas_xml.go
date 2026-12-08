package render

import (
	"encoding/xml"
	"fmt"
	"image"
	"io"

	"github.com/hajimehoshi/ebiten/v2"
)

// textureAtlasXML is the TextureAtlas XML format: <TextureAtlas imagePath="..."><SubTexture name="..." x="" y="" width="" height=""/>...</TextureAtlas>.
type textureAtlasXML struct {
	XMLName     xml.Name `xml:"TextureAtlas"`
	SubTextures []struct {
		Name   string `xml:"name,attr"`
		X      int    `xml:"x,attr"`
		Y      int    `xml:"y,attr"`
		Width  int    `xml:"width,attr"`
		Height int    `xml:"height,attr"`
	} `xml:"SubTexture"`
}

// ParseTextureAtlasXML is an AtlasParser for the TextureAtlas XML format: each SubTexture's name (kept as written) maps to the rectangle at x, y of width by height pixels. imagePath and any other attributes are ignored: the caller loads the image. It fails on malformed XML, a different root element, or a SubTexture with a non-positive size; NewAtlas checks the rest.
func ParseTextureAtlasXML(r io.Reader) ([]Entry, error) {
	var doc textureAtlasXML
	if err := xml.NewDecoder(r).Decode(&doc); err != nil {
		return nil, fmt.Errorf("render: texture atlas XML: %w", err)
	}
	entries := make([]Entry, len(doc.SubTextures))
	for i, st := range doc.SubTextures {
		if st.Width <= 0 || st.Height <= 0 {
			return nil, fmt.Errorf("render: texture atlas XML: SubTexture %q has size %d by %d", st.Name, st.Width, st.Height)
		}
		entries[i] = Entry{Name: st.Name, Rect: image.Rect(st.X, st.Y, st.X+st.Width, st.Y+st.Height)}
	}
	return entries, nil
}

// LoadTextureAtlasXML is LoadAtlas with ParseTextureAtlasXML: an Atlas over img from a TextureAtlas XML description read from r.
func LoadTextureAtlasXML(img *ebiten.Image, r io.Reader) (*Atlas, error) {
	return LoadAtlas(img, r, ParseTextureAtlasXML)
}
