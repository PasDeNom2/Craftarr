package players

import (
	"testing"

	"github.com/craftarr/craftarr/v2/internal/nbt"
)

func TestParseStatsAndAdvancements(t *testing.T) {
	st := parseStats([]byte(`{"stats":{"minecraft:custom":{"minecraft:play_time":72000,"minecraft:walk_one_cm":12300,"minecraft:fall_one_cm":900,"minecraft:deaths":2},"minecraft:mined":{"minecraft:stone":5,"minecraft:dirt":9}}}`))
	if st == nil || st.PlaySeconds != 3600 || st.Meters != 123 || st.BlocksMined != 14 || st.TopMined[0].ID != "minecraft:dirt" || st.Deaths != 2 {
		t.Fatalf("%+v", st)
	}
	adv, n := parseAdvancements([]byte(`{"minecraft:story/root":{"criteria":{"a":"2026-01-02 03:04:05 +0000"},"done":true},"minecraft:recipes/x":{"done":true},"minecraft:end/root":{"criteria":{},"done":false},"DataVersion":4000}`))
	if len(adv) != 1 || n != 1 || adv[0].At == 0 {
		t.Fatalf("%+v %d", adv, n)
	}
}

func TestParseData(t *testing.T) {
	old, err := nbt.ParseText(`{Health:18.5f, foodLevel:17, XpLevel:3, XpP:0.5f, playerGameType:0, Dimension:"minecraft:the_nether", Pos:[1.26d,64d,-3d],
		Inventory:[{Slot:0b,id:"minecraft:diamond_sword",Count:1b,tag:{Damage:5,Enchantments:[{id:"minecraft:sharpness",lvl:5s}],display:{Name:'{"text":"Excalibur"}'}}},
		{Slot:103b,id:"minecraft:iron_helmet",Count:1b}], Attributes:[{Name:"generic.max_health",Base:24.0d}]}`)
	if err != nil {
		t.Fatal(err)
	}
	d := parseData(old)
	if d.Health != 18.5 || d.MaxHealth != 24 || d.Pos[0] != 1.3 || len(d.Inventory) != 1 || d.Equipment["head"].ID != "minecraft:iron_helmet" {
		t.Fatalf("%+v", d)
	}
	if it := d.Inventory[0]; it.Name != "Excalibur" || it.Damage != 5 || it.Enchants[0].Level != 5 {
		t.Fatalf("%+v", it)
	}
	recent, err := nbt.ParseText(`{Health:20f, equipment:{feet:{id:"minecraft:boots",count:1}}, Inventory:[{Slot:1b,id:"minecraft:bow",count:1,components:{"minecraft:enchantments":{"minecraft:power":3},"minecraft:custom_name":{text:"A",extra:["B"]}}}], LastDeathLocation:{dimension:"minecraft:overworld",pos:[I;1,2,3]}}`)
	if err != nil {
		t.Fatal(err)
	}
	d = parseData(recent)
	if d.Equipment["feet"].ID == "" || d.Inventory[0].Name != "AB" || d.Inventory[0].Enchants[0].ID != "minecraft:power" || len(d.DeathPos) != 3 {
		t.Fatalf("%+v", d)
	}
}
