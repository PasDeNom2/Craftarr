package rcon

import (
	"bufio"
	"encoding/binary"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// fakeServer imite un serveur Minecraft : authentification, réponse fragmentée en 4096 octets,
// et fermeture de la connexion si deux paquets arrivent dans la même lecture (comportement de Minecraft).
func fakeServer(t *testing.T, password string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(conn net.Conn) {
				defer conn.Close()
				rd := bufio.NewReader(conn)
				send := func(id, typ int32, body string) {
					b := make([]byte, 14+len(body))
					binary.LittleEndian.PutUint32(b[0:], uint32(10+len(body)))
					binary.LittleEndian.PutUint32(b[4:], uint32(id))
					binary.LittleEndian.PutUint32(b[8:], uint32(typ))
					copy(b[12:], body)
					conn.Write(b)
				}
				for {
					var size int32
					if binary.Read(rd, binary.LittleEndian, &size) != nil {
						return
					}
					b := make([]byte, size)
					if _, err := io.ReadFull(rd, b); err != nil {
						return
					}
					id := int32(binary.LittleEndian.Uint32(b))
					typ := int32(binary.LittleEndian.Uint32(b[4:]))
					body := string(b[8 : size-2])
					switch {
					case typ == typeAuth && body == password:
						send(id, typeCommand, "")
					case typ == typeAuth:
						send(-1, typeCommand, "")
						return
					case typ == typeCommand && body == "list":
						send(id, typeResponse, strings.Repeat("a", 4096)) // réponse en deux fragments
						send(id, typeResponse, "fin")
					case typ == typeCommand:
						send(id, typeResponse, "ok:"+body)
					default: // Minecraft ne connaît que l'authentification et les commandes
						return
					}
					if rd.Buffered() > 0 { // plusieurs paquets d'un coup : Minecraft coupe
						return
					}
				}
			}(conn)
		}
	}()
	return ln.Addr().String()
}

func TestCommandAndFragments(t *testing.T) {
	c := New(fakeServer(t, "secret"), "secret")
	defer c.Close()
	out, err := c.Command("/say bonjour")
	if err != nil || out != "ok:say bonjour" {
		t.Fatalf("réponse %q, err %v", out, err)
	}
	out, err = c.Command("list")
	if err != nil || len(out) != 4099 || !strings.HasSuffix(out, "fin") {
		t.Fatalf("réponse fragmentée : %d octets, err %v", len(out), err)
	}
}

func TestBadPassword(t *testing.T) {
	c := New(fakeServer(t, "secret"), "faux")
	if _, err := c.Command("list"); err != ErrAuth {
		t.Fatalf("attendu ErrAuth, obtenu %v", err)
	}
}

func TestReconnect(t *testing.T) {
	c := New(fakeServer(t, "secret"), "secret")
	if _, err := c.Command("a"); err != nil {
		t.Fatal(err)
	}
	c.conn.Close() // connexion coupée côté client (simule un redémarrage du serveur)
	if out, err := c.Command("b"); err != nil || out != "ok:b" {
		t.Fatalf("après reconnexion : %q, %v", out, err)
	}
}

// Un serveur lent a reçu la commande : elle ne doit pas être envoyée une deuxième fois.
func TestSlowReplyIsNotSentTwice(t *testing.T) {
	old, oldSave := replyTimeout, saveTimeout
	replyTimeout, saveTimeout = 100*time.Millisecond, 5*time.Second
	defer func() { replyTimeout, saveTimeout = old, oldSave }()
	var n atomic.Int32
	c := New(slowServer(t, &n, 400*time.Millisecond), "secret")
	defer c.Close()
	if _, err := c.Command("give Steve diamond"); err == nil {
		t.Fatal("délai dépassé attendu")
	}
	if n.Load() != 1 {
		t.Fatalf("commande reçue %d fois", n.Load())
	}
	if out, err := c.Command("save-all flush"); err != nil || out != "ok" {
		t.Fatalf("sauvegarde lente : %q, %v", out, err)
	}
}

// slowServer accepte toute authentification et répond à chaque commande après un délai.
func slowServer(t *testing.T, n *atomic.Int32, delay time.Duration) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				for {
					var size int32
					if binary.Read(conn, binary.LittleEndian, &size) != nil {
						return
					}
					b := make([]byte, size)
					if _, err := io.ReadFull(conn, b); err != nil {
						return
					}
					typ, body := int32(typeResponse), "ok"
					if int32(binary.LittleEndian.Uint32(b[4:])) == typeAuth {
						typ, body = typeCommand, ""
					} else {
						n.Add(1)
						time.Sleep(delay)
					}
					out := make([]byte, 14+len(body))
					binary.LittleEndian.PutUint32(out, uint32(10+len(body)))
					copy(out[4:], b[:4])
					binary.LittleEndian.PutUint32(out[8:], uint32(typ))
					copy(out[12:], body)
					conn.Write(out)
				}
			}()
		}
	}()
	return ln.Addr().String()
}
