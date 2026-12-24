package i18n

import (
	"slices"
	"strings"
	"testing"
)

func TestTranslate(t *testing.T) {
	SetLang("en-GB")
	defer SetLang("fr")
	for in, want := range map[string]string{
		"Redémarrage du serveur dans 5 minutes.": "Restart of the server in 5 minutes.",
		"Survie a démarré.":                      "Survie has started.",
		"Survie a planté. Arrêt inattendu (code 1). Redémarrage automatique…": "Survie crashed. Unexpected stop (code 1). Restarting automatically…",
		"texte libre": "texte libre",
	} {
		if got := T(in); got != want {
			t.Errorf("%q : %q, attendu %q", in, got, want)
		}
	}
	SetLang("fr")
	if T("Démarrage") != "Démarrage" {
		t.Error("le français ne doit pas être traduit")
	}
}

// Une traduction garde exactement les trous de sa clé.
func TestHoles(t *testing.T) {
	exact, rules := load()
	if len(exact) < 100 || len(rules) < 50 {
		t.Fatalf("dictionnaire incomplet : %d textes, %d motifs", len(exact), len(rules))
	}
	for _, r := range rules {
		a, b := slices.Clone(r.order), hole.FindAllString(strings.ReplaceAll(r.to, "=}", "}"), -1)
		slices.Sort(a)
		slices.Sort(b)
		if !slices.Equal(a, b) {
			t.Errorf("%s : trous %v / %v", r.re, a, b)
		}
	}
}
