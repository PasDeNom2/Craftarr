package content

import (
	"context"
	"os"
	"testing"
)

func TestVersionKey(t *testing.T) {
	for _, c := range []struct{ a, b, mc string }{
		{"imfast-NEOFORGE-26.1.2-1.0.3.jar", "1.0.3+26.1.2-neoforge", "26.1.2"},
		{"PlayerAnimationLibMerged-1.2.10-mc.26.1.jar", "1.2.10+mc.26.1", "26.1.2"},
		{"mod-1.21.1-2.0.0-beta.4.jar", "2.0.0-beta4", "1.21.1"},
	} {
		if a, b := versionKey(c.a, c.mc), versionKey(c.b, c.mc); a == "" || a != b {
			t.Errorf("%s = %q ; %s = %q", c.a, a, c.b, b)
		}
	}
	for _, c := range [][2]string{{"mod-1.0.3.jar", "1.0.4"}, {"mod-2.0.0-beta.4.jar", "2.0.0"}, {"mod-2.0.0.jar", "12.0.0"}} {
		if versionKey(c[0], "1.21.1") == versionKey(c[1], "1.21.1") {
			t.Errorf("%v confondus", c)
		}
	}
	if versionKey("mod-1.21.1.jar", "1.21.1") != "" {
		t.Error("version de Minecraft prise pour celle du mod")
	}
	if !sameMod("Entity Culling Fabric/Forge", "EntityCulling") || sameMod("Resonance", "Deep Resonance") || sameMod("More Overlays Updated", "More Overlays") {
		t.Error("noms")
	}
}

func TestTwinLive(t *testing.T) {
	if os.Getenv("CRAFTARR_LIVE") == "" {
		t.Skip("CRAFTARR_LIVE non défini")
	}
	c, _ := newCAS(t)
	m := NewModrinth(c.pool)
	ok := 0
	for _, x := range [][5]string{
		{"EntityCulling Fabric/Forge", "entityculling", "entityculling-neoforge-1.12.3-mc26.1.2.jar", "26.1.2", "neoforge"},
		{"ImmediatelyFast", "immediatelyfast", "imfast-NEOFORGE-26.1.2-1.0.3.jar", "26.1.2", "neoforge"},
		{"ServerCore", "servercore", "servercore-neoforge-1.5.19+26.1.2.jar", "26.1.2", "neoforge"},
		{"Player Animation Library", "player-animation-library", "PlayerAnimationLibMerged-1.2.10-mc.26.1.jar", "26.1.2", "neoforge"},
		{"Ancient Remnants", "ancient-remnants", "ancient_remnants-1.0.2.2-26.1.2.jar", "26.1.2", "neoforge"},
		{"BetterBlockz", "betterblockz", "betterblockz-0.3.3-26.1.2-neoforge.jar", "26.1.2", "neoforge"},
		{"BetterBlockz: Decorz", "betterblockz-decorz", "decorz-0.1.1-26.1.2-neoforge.jar", "26.1.2", "neoforge"},
		{"Z Core", "z-core", "z_core-0.1.3-26.1.2-neoforge.jar", "26.1.2", "neoforge"},
		{"Resonance", "resonance", "resonance-neoforge-26.1.2-1.0.2.jar", "26.1.2", "neoforge"},
		{"Anima", "anima", "Anima-1.0.3+Neoforge-26.1.2.jar", "26.1.2", "neoforge"},
		{"More Overlays Updated", "more-overlays-updated", "moreoverlays-1.24.4-mc26.1.2-neoforge.jar", "26.1.2", "neoforge"},
	} {
		f, client := m.Twin(context.Background(), x[0], x[1], []string{"Quelqu'un"}, x[2], x[3], x[4])
		if x[0] == "Resonance" && (f != nil || client) {
			t.Error("homonyme pris pour le mod")
		}
		if f != nil {
			ok++
			t.Logf("%-28s → %s (%s) client=%v", x[0], f.Path, f.Meta.Name, client)
		} else {
			t.Logf("%-28s → absent, client=%v", x[0], client)
		}
	}
	if ok < 5 {
		t.Fatal(ok)
	}
}
