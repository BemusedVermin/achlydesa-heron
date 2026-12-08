package render

import (
	"image"
	"slices"
	"strings"
	"testing"

	"github.com/hajimehoshi/ebiten/v2"
)

const testSheet = `<TextureAtlas imagePath="sprites.png">
	<SubTexture name="dirt_01.png" x="0" y="0" width="12" height="14"/>
	<SubTexture name="anvil.png" x="12" y="2" width="4" height="5"/>
</TextureAtlas>`

func TestAtlasXML(t *testing.T) {
	img := ebiten.NewImage(16, 16)
	a, err := LoadAtlas(img, strings.NewReader(testSheet), ParseTextureAtlasXML)
	if err != nil {
		t.Fatal(err)
	}
	if r, ok := a.Rect("anvil.png"); !ok || r != image.Rect(12, 2, 16, 7) {
		t.Errorf("anvil = %v, %v", r, ok)
	}
	if got, r := a.Get("dirt_01.png"); got != img || r != image.Rect(0, 0, 12, 14) {
		t.Errorf("Get dirt = %p %v", got, r)
	}
	if got, _ := a.Get("missing.png"); got != nil {
		t.Error("Get of a missing name returned an image")
	}
	if names := a.Names(); !slices.Equal(names, []string{"anvil.png", "dirt_01.png"}) || a.Len() != 2 || a.Image() != img {
		t.Errorf("Names = %v, Len = %d", names, a.Len())
	}
	if n := testing.AllocsPerRun(100, func() { a.Get("anvil.png"); a.Rect("dirt_01.png") }); n != 0 {
		t.Errorf("lookup allocates %v times", n)
	}

	sub := func(attrs string) string { return `<TextureAtlas><SubTexture ` + attrs + `/></TextureAtlas>` }
	cases := []struct{ name, xml, want string }{
		{"malformed", `<TextureAtlas><SubTexture name="a"`, "XML"},
		{"wrong root", `<Atlas/>`, "XML"},
		{"not a number", sub(`name="a" x="one" y="0" width="1" height="1"`), "XML"},
		{"empty sheet", `<TextureAtlas imagePath="x.png"></TextureAtlas>`, "no sprites"},
		{"empty name", sub(`name="" x="0" y="0" width="1" height="1"`), "empty name"},
		{"zero size", sub(`name="a" x="0" y="0" width="0" height="1"`), "size"},
		{"negative size", sub(`name="a" x="4" y="0" width="-2" height="1"`), "size"},
		{"outside", sub(`name="a" x="10" y="10" width="8" height="2"`), "outside"},
		{"negative origin", sub(`name="a" x="-1" y="0" width="2" height="2"`), "outside"},
		{"duplicate", `<TextureAtlas><SubTexture name="a" x="0" y="0" width="1" height="1"/><SubTexture name="a" x="1" y="0" width="1" height="1"/></TextureAtlas>`, "twice"},
	}
	for _, c := range cases {
		if _, err := LoadAtlas(img, strings.NewReader(c.xml), ParseTextureAtlasXML); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want one mentioning %q", c.name, err, c.want)
		}
	}
	if _, err := LoadAtlas(nil, strings.NewReader(testSheet), ParseTextureAtlasXML); err == nil {
		t.Error("nil image accepted")
	}
}

func TestGridEntries(t *testing.T) {
	es, err := GridEntries(8, 4, 3, 2, func(c, r int) string { return string(rune('a'+r)) + string(rune('0'+c)) })
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 6 || es[4] != (Entry{Name: "b1", Rect: image.Rect(8, 4, 16, 8)}) {
		t.Fatalf("entries %v", es)
	}
	a, err := NewAtlas(ebiten.NewImage(24, 8), es)
	if err != nil || a.Len() != 6 {
		t.Fatalf("grid atlas: %v", err)
	}
	if _, err := NewAtlas(ebiten.NewImage(23, 8), es); err == nil {
		t.Error("grid wider than the image accepted")
	}
	if _, err := GridEntries(0, 4, 3, 2, func(int, int) string { return "x" }); err == nil {
		t.Error("zero cell width accepted")
	}
	if _, err := GridEntries(8, 4, 3, 2, nil); err == nil {
		t.Error("nil namer accepted")
	}
	if _, err := LoadAtlas(ebiten.NewImage(8, 8), strings.NewReader(""), nil); err == nil {
		t.Error("nil parser accepted")
	}
}
