// Package hub diffuse les messages temps réel par sujet (topic) aux connexions WebSocket abonnées.
// Chaque message est encodé une seule fois, puis copié dans la file de chaque abonné sans jamais bloquer
// l'émetteur : un client trop lent est déconnecté plutôt que de ralentir les autres.
package hub

import (
	"encoding/json"
	"sync"
)

// QueueSize : messages en attente par connexion avant déconnexion (≈ 1 Mo avec des lots de logs).
const QueueSize = 256

// Conn : une connexion cliente. Allow décide, à chaque publication, si un message lié à un serveur
// peut lui être envoyé (les droits peuvent changer pendant la connexion).
type Conn struct {
	Send   chan []byte
	Allow  func(serverID string) bool
	closed bool
	topics map[string]struct{}
	once   sync.Once
	Done   chan struct{} // fermé quand le hub abandonne la connexion (file pleine)
}

func NewConn(allow func(string) bool) *Conn {
	return &Conn{Send: make(chan []byte, QueueSize), Allow: allow, topics: map[string]struct{}{}, Done: make(chan struct{})}
}

type Hub struct {
	mu    sync.Mutex
	subs  map[string]map[*Conn]struct{}
	watch map[string]func(active bool)
}

func New() *Hub {
	return &Hub{subs: map[string]map[*Conn]struct{}{}, watch: map[string]func(bool){}}
}

// Watch appelle fn quand le sujet gagne son premier abonné (true) ou perd le dernier (false) : un flux
// coûteux (mesures Docker…) ne tourne que si quelqu'un regarde. fn est appelée sous le verrou du hub :
// elle ne doit pas rappeler le hub ni bloquer.
func (h *Hub) Watch(topic string, fn func(active bool)) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.watch[topic] = fn
}

func (h *Hub) changed(topic string, active bool) {
	if fn := h.watch[topic]; fn != nil {
		fn(active)
	}
}

// Encode prépare un message JSON une fois pour tous les destinataires.
func Encode(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err) // types internes : une erreur ici est un bogue
	}
	return b
}

// Subscribe abonne c au sujet et met initial (état courant, tampon de logs…) en tête de sa file,
// atomiquement : aucune publication ne peut s'intercaler entre l'instantané et l'abonnement.
func (h *Hub) Subscribe(c *Conn, topic string, initial ...[]byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if c.closed {
		return
	}
	m := h.subs[topic]
	if m == nil {
		m = map[*Conn]struct{}{}
		h.subs[topic] = m
		defer h.changed(topic, true)
	}
	m[c] = struct{}{}
	c.topics[topic] = struct{}{}
	for _, b := range initial {
		h.enqueue(c, b)
	}
}

func (h *Hub) Unsubscribe(c *Conn, topic string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.unsub(c, topic)
}

func (h *Hub) unsub(c *Conn, topic string) {
	if m := h.subs[topic]; m != nil {
		delete(m, c)
		if len(m) == 0 {
			delete(h.subs, topic)
			h.changed(topic, false)
		}
	}
	delete(c.topics, topic)
}

// Remove retire la connexion de tous ses sujets (fin de connexion).
func (h *Hub) Remove(c *Conn) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for t := range c.topics {
		h.unsub(c, t)
	}
	c.closed = true
	c.once.Do(func() { close(c.Done) })
}

// Publish envoie b aux abonnés du sujet autorisés à voir serverID (vide = pas de restriction).
func (h *Hub) Publish(topic, serverID string, b []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.subs[topic] {
		if serverID != "" && c.Allow != nil && !c.Allow(serverID) {
			continue
		}
		h.enqueue(c, b)
	}
}

// HasSubscribers : sert à n'ouvrir des flux coûteux (stats…) que si quelqu'un regarde.
func (h *Hub) HasSubscribers(topic string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subs[topic]) > 0
}

func (h *Hub) enqueue(c *Conn, b []byte) {
	select {
	case c.Send <- b:
	default: // client trop lent : on le lâche
		for t := range c.topics {
			if m := h.subs[t]; m != nil {
				delete(m, c)
				if len(m) == 0 {
					delete(h.subs, t)
					h.changed(t, false)
				}
			}
		}
		c.topics = map[string]struct{}{}
		c.closed = true
		c.once.Do(func() { close(c.Done) })
	}
}
