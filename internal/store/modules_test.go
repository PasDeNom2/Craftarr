package store

import (
	"context"
	"errors"
	"testing"
)

func TestPortsAndExtras(t *testing.T) {
	st := openTest(t)
	ctx := context.Background()
	a := &Server{Name: "A", Kind: "paper", RAMMB: 1024, Settings: map[string]string{"level-seed": "42"}}
	if err := st.CreateServer(ctx, a); err != nil || a.Port != 25565 {
		t.Fatal(err, a.Port)
	}
	a.Extras = Extras{MapPort: 25566, RemovedMods: []string{"modrinth/x"}}
	if err := st.UpdateServer(ctx, a); err != nil {
		t.Fatal(err)
	}
	b := &Server{Name: "B", Kind: "paper", RAMMB: 1024}
	if err := st.CreateServer(ctx, b); err != nil || b.Port != 25567 { // 25566 : pris par un module
		t.Fatal(err, b.Port)
	}
	if err := st.CreateServer(ctx, &Server{Name: "C", Kind: "paper", RAMMB: 1024, Port: 25566}); !errors.Is(err, ErrPortTaken) {
		t.Fatal(err)
	}
	b.Port = 25565
	if err := st.UpdateServer(ctx, b); !errors.Is(err, ErrPortTaken) {
		t.Fatal(err)
	}
	got, err := st.ServerByID(ctx, a.ID)
	if err != nil || got.Extras.MapPort != 25566 || len(got.Extras.RemovedMods) != 1 || got.Settings["level-seed"] != "42" {
		t.Fatalf("%+v %v", got, err)
	}
	if p, err := st.FreePort(ctx, 25565); err != nil || p != 25568 {
		t.Fatal(p, err)
	}
}

func TestMetrics(t *testing.T) {
	st := openTest(t)
	ctx := context.Background()
	s := &Server{Name: "A", Kind: "paper", RAMMB: 1024}
	if err := st.CreateServer(ctx, s); err != nil {
		t.Fatal(err)
	}
	f := func(v float64) *float64 { return &v }
	h := int64(500_000 * 3600_000)
	for i := int64(0); i < 60; i++ {
		m := Metric{At: h + i*60_000, CPU: f(float64(i) / 100)}
		if i == 30 { // une seule mesure de TPS : les minutes inconnues ne comptent pas pour zéro
			m.TPS = f(18)
		}
		if err := st.PutMetric(ctx, s.ID, m); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.RollMetrics(ctx, h+3600_000); err != nil {
		t.Fatal(err)
	}
	hs, err := st.Metrics(ctx, s.ID, 0, true)
	if err != nil || len(hs) != 1 || *hs[0].TPS != 18 || *hs[0].CPUMax != 0.59 || hs[0].Players != nil {
		t.Fatalf("%+v %v", hs, err)
	}
	if err := st.RollMetrics(ctx, h+72*3600_000); err != nil {
		t.Fatal(err)
	}
	if ms, _ := st.Metrics(ctx, s.ID, 0, false); len(ms) != 0 {
		t.Fatal("minutes de plus de 48 h conservées", len(ms))
	}
}

func TestPlayerUUIDAndUnusedBlobs(t *testing.T) {
	st := openTest(t)
	ctx := context.Background()
	s := &Server{Name: "A", Kind: "paper", RAMMB: 1024}
	st.CreateServer(ctx, s)
	st.PlayerJoined(ctx, s.ID, "Zoe", "11111111-2222-3333-8444-555555555555", 1)
	if u := st.PlayerUUID(ctx, "Zoe"); u != "" {
		t.Fatal("UUID hors ligne proposé ailleurs", u)
	}
	st.PlayerJoined(ctx, s.ID, "Ana", "11111111-2222-4333-8444-555555555555", 1)
	if st.PlayerUUID(ctx, "Ana") == "" {
		t.Fatal("UUID Mojang absent")
	}
	for _, h := range []string{"aa", "bb", "cc"} {
		st.PutBlob(ctx, &Blob{SHA256: h, Size: 5})
	}
	st.ReplaceInstalled(ctx, s.ID, nil, []InstalledFile{{Path: "mods/a.jar", SHA256: "aa", Origin: "pack"}})
	st.DB.Exec(`INSERT INTO profiles (id, server_id, name, kind, installed, created_at, last_used_at) VALUES ('p', ?, 'P', 'paper', '[{"Path":"x","SHA256":"bb"}]', 1, 1)`, s.ID)
	l, err := st.UnusedBlobs(ctx, Now()+1000)
	if err != nil || len(l) != 1 || l[0].SHA256 != "cc" {
		t.Fatalf("%+v %v", l, err)
	}
}
