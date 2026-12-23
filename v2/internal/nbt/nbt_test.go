package nbt

import (
	"bytes"
	"math"
	"reflect"
	"testing"
)

func sample() *File {
	return &File{Compression: "gzip", RootName: "", Root: Compound{
		{"b", int8(-3)}, {"s", int16(300)}, {"i", int32(-70000)}, {"l", int64(1) << 60}, {"f", float32(0.1)}, {"d", 1e300},
		{"inf", math.Inf(-1)}, {"txt", "é \"q\" \\ \n 😀\x00fin"}, {"clé bizarre: 1", "123"}, {"ba", []int8{-1, 2}}, {"ia", []int32{4, -5}}, {"la", []int64{}},
		{"pos", List{Double, []any{1.5, -2.0}}}, {"vide", List{}},
		{"items", List{CompoundTag, []any{Compound{{"id", "minecraft:stone"}}, Compound{}}}},
		{"nested", Compound{{"list", List{ListTag, []any{List{Int, []any{int32(1)}}}}}}},
	}}
}

func TestRoundTrip(t *testing.T) {
	for _, z := range []string{"", "gzip", "zlib"} {
		f := sample()
		f.Compression = z
		b, err := f.Encode()
		if err != nil {
			t.Fatal(err)
		}
		g, err := Decode(b)
		if err != nil {
			t.Fatal(err)
		}
		if g.Compression != z {
			t.Fatalf("compression %q au lieu de %q", g.Compression, z)
		}
		b2, _ := g.Encode()
		if !bytes.Equal(b, b2) {
			t.Fatalf("%q : octets différents après relecture", z)
		}
		c, err := ParseText(g.Text())
		if err != nil {
			t.Fatalf("%v\n%s", err, g.Text())
		}
		b3, err := (&File{Compression: z, Root: c}).Encode()
		if err != nil || !bytes.Equal(b, b3) {
			t.Fatalf("SNBT : octets différents (%v)\n%s", err, g.Text())
		}
	}
}

func TestParse(t *testing.T) {
	c, err := ParseText(`{a:1b, 'b c': [I;1,2], d:minecraft.stone, e:true, f:[1.5,2.5,], g:-3.5f, h:1e3}`)
	if err != nil {
		t.Fatal(err)
	}
	want := Compound{{"a", int8(1)}, {"b c", []int32{1, 2}}, {"d", "minecraft.stone"}, {"e", int8(1)}, {"f", List{Double, []any{1.5, 2.5}}}, {"g", float32(-3.5)}, {"h", 1000.0}}
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("%#v", c)
	}
	for _, bad := range []string{"", "{", "{a}", "{a:}", "{a:1,a:2}", "[1]", "{a:[1,2b]}", "{a:300b}", `{a:"x}`, "{a:1} b", "{a:[X;1]}"} {
		if _, err := ParseText(bad); err == nil {
			t.Errorf("%q accepté", bad)
		}
	}
	if _, err := ParseText("{\n a: 1,\n b: ?\n}"); err == nil || err.(*SyntaxError).Line != 3 {
		t.Errorf("ligne de l'erreur : %v", err)
	}
}

func TestDecodeHostile(t *testing.T) {
	b, _ := (&File{Root: sample().Root}).Encode()
	for i := 0; i < len(b); i++ { // tronqué n'importe où : une erreur, jamais une panique
		if _, err := Decode(b[:i]); err == nil {
			t.Fatalf("tronqué à %d accepté", i)
		}
	}
	if _, err := Decode([]byte{CompoundTag, 0, 0, ListTag, 0, 0, Int, 0x7f, 0xff, 0xff, 0xff}); err == nil {
		t.Fatal("liste démesurée acceptée")
	}
}
