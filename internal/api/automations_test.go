package api

import (
	"encoding/json"
	"testing"

	"github.com/craftarr/craftarr/v2/internal/auth"
	"github.com/craftarr/craftarr/v2/internal/automation"
	"github.com/craftarr/craftarr/v2/internal/store"
)

func TestAutoPerm(t *testing.T) {
	cases := []struct {
		a    store.Automation
		want auth.Perm
	}{
		{store.Automation{Action: "backup"}, auth.PermBackup},
		{store.Automation{Action: "command"}, auth.PermConsole},
		{store.Automation{Action: "restart"}, auth.PermControl},
		{store.Automation{Action: "steps", Steps: []store.Step{{Type: "wait"}}}, auth.PermView},
		{store.Automation{Action: "steps", Steps: []store.Step{{Type: "say"}, {Type: "wait"}, {Type: "power", Action: "restart"}, {Type: "backup"}}},
			auth.PermConsole | auth.PermControl | auth.PermBackup},
	}
	for i, c := range cases {
		if got := autoPerm(c.a); got != c.want {
			t.Errorf("cas %d : %v, attendu %v", i, got.Names(), c.want.Names())
		}
	}
	// un compte qui n'a que la sauvegarde ne peut pas créer une suite qui redémarre
	if auth.PermBackup.Has(cases[4].want) {
		t.Fatal("union des droits non exigée")
	}
}

func TestAutomationBodyModel(t *testing.T) {
	var b AutomationBody
	raw := `{"name":"Maintenance","action":"steps","trigger":"cron","cron":"0 4 * * 1","players":"empty","enabled":true,
		"steps":[{"type":"say","message":"Redémarrage"},{"type":"wait","seconds":30},{"type":"power","action":"restart"}]}`
	if err := json.Unmarshal([]byte(raw), &b); err != nil {
		t.Fatal(err)
	}
	a := b.model()
	if err := automation.Validate(&a); err != nil {
		t.Fatal(err)
	}
	if len(a.Steps) != 3 || a.Steps[2].Action != "restart" || a.Cron != "0 4 * * 1" || a.Players != "empty" {
		t.Fatalf("modèle = %+v", a)
	}
}
