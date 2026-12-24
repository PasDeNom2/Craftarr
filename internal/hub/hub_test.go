package hub

import "testing"

func TestPublishFilterAndSlowClient(t *testing.T) {
	h := New()
	all := NewConn(func(string) bool { return true })
	none := NewConn(func(string) bool { return false })
	h.Subscribe(all, "fleet", []byte("snap"))
	h.Subscribe(none, "fleet")
	h.Publish("fleet", "srv1", []byte("x"))
	if len(all.Send) != 2 || len(none.Send) != 0 {
		t.Fatalf("filtrage : %d / %d", len(all.Send), len(none.Send))
	}
	if b := <-all.Send; string(b) != "snap" {
		t.Fatal("l'instantané doit précéder les publications")
	}
	// un client qui ne lit plus est lâché sans bloquer l'émetteur
	for i := 0; i < QueueSize+10; i++ {
		h.Publish("fleet", "srv1", []byte("y"))
	}
	select {
	case <-all.Done:
	default:
		t.Fatal("client lent non déconnecté")
	}
	if h.HasSubscribers("fleet") != true { // « none » reste abonné
		t.Fatal("abonné restant")
	}
	h.Remove(none)
	if h.HasSubscribers("fleet") {
		t.Fatal("sujet non nettoyé")
	}
}

func TestWatch(t *testing.T) {
	h := New()
	var got []bool
	h.Watch("stats", func(a bool) { got = append(got, a) })
	a, b := NewConn(nil), NewConn(nil)
	h.Subscribe(a, "stats")
	h.Subscribe(b, "stats")
	h.Unsubscribe(a, "stats")
	h.Remove(b)
	h.Subscribe(a, "fleet")
	if len(got) != 2 || !got[0] || got[1] {
		t.Fatalf("transitions : %v", got)
	}
}
