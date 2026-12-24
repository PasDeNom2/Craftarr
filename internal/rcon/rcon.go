// Package rcon implémente le protocole RCON de Minecraft (variante du protocole Source).
// Une connexion persistante par serveur, requêtes sérialisées, reconnexion transparente.
package rcon

import (
	"bufio"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"time"
)

const (
	typeAuth     = 3
	typeCommand  = 2
	typeResponse = 0
	maxPayload   = 4096 // taille d'un fragment de réponse côté serveur
	maxCommand   = 1446 // limite de Minecraft pour une commande RCON
)

var ErrAuth = errors.New("RCON : mot de passe refusé")

// Client : connexion RCON réutilisable, sûre pour un usage concurrent.
type Client struct {
	addr, password string
	mu             sync.Mutex
	conn           net.Conn
	rd             *bufio.Reader
	id             int32
}

func New(addr, password string) *Client { return &Client{addr: addr, password: password} }

// Délais de réponse : « save-all flush » ne répond qu'une fois le monde entier écrit, ce qui prend
// plusieurs minutes sur un gros modpack.
var replyTimeout, saveTimeout = 30 * time.Second, 10 * time.Minute

// Command exécute une commande et renvoie la réponse du serveur. Une connexion morte est rouverte
// une fois avant d'abandonner. Un serveur trop lent n'est pas une connexion morte : la commande a été
// reçue, la renvoyer l'exécuterait deux fois.
func (c *Client) Command(cmd string) (string, error) {
	cmd = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(cmd), "/"))
	if cmd == "" {
		return "", errors.New("commande vide")
	}
	if len(cmd) > maxCommand {
		return "", fmt.Errorf("commande trop longue (%d octets, maximum %d)", len(cmd), maxCommand)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for {
		reused := c.conn != nil
		if !reused {
			if err := c.connect(); err != nil {
				return "", err
			}
		}
		out, err := c.exec(cmd)
		if err == nil {
			return out, nil
		}
		c.closeLocked()
		var ne net.Error
		slow := errors.As(err, &ne) && ne.Timeout()
		if slow {
			return "", fmt.Errorf("le serveur n'a pas répondu à temps : %w", err)
		}
		if !reused {
			return "", err
		}
	}
}

// Close ferme la connexion (elle sera rouverte à la prochaine commande).
func (c *Client) Close() {
	c.mu.Lock()
	c.closeLocked()
	c.mu.Unlock()
}

func (c *Client) closeLocked() {
	if c.conn != nil {
		c.conn.Close()
		c.conn, c.rd = nil, nil
	}
}

func (c *Client) connect() error {
	conn, err := net.DialTimeout("tcp", c.addr, 5*time.Second)
	if err != nil {
		return fmt.Errorf("RCON injoignable : %w", err)
	}
	c.conn, c.rd = conn, bufio.NewReader(conn)
	id := c.next()
	if err := c.write(id, typeAuth, c.password); err != nil {
		c.closeLocked()
		return err
	}
	for {
		rid, typ, _, err := c.read()
		if err != nil {
			c.closeLocked()
			return err
		}
		if typ == typeCommand { // réponse d'authentification (type 2)
			if rid == -1 {
				c.closeLocked()
				return ErrAuth
			}
			return nil
		}
	}
}

// exec envoie la commande et lit sa réponse. Minecraft découpe les longues réponses en fragments de
// 4096 octets : un fragment plus court termine la réponse. (La technique du paquet « sentinelle » du
// protocole Source est inutilisable : Minecraft ferme la connexion s'il reçoit deux paquets d'un coup.)
func (c *Client) exec(cmd string) (string, error) {
	id := c.next()
	if err := c.write(id, typeCommand, cmd); err != nil {
		return "", err
	}
	var sb strings.Builder
	wait := replyTimeout
	if strings.HasPrefix(cmd, "save-all") {
		wait = saveTimeout
	}
	for {
		rid, _, body, err := c.readWithin(wait)
		if err != nil {
			var ne net.Error
			if sb.Len() > 0 && errors.As(err, &ne) && ne.Timeout() {
				c.closeLocked()         // une lecture interrompue peut avoir laissé un paquet à moitié lu
				return sb.String(), nil // dernier fragment de 4096 octets pile : pas de suite
			}
			return "", err
		}
		if rid != id {
			continue
		}
		sb.WriteString(body)
		if len(body) < maxPayload {
			return sb.String(), nil
		}
		wait = 300 * time.Millisecond // la suite, s'il y en a une, arrive aussitôt
	}
}

func (c *Client) next() int32 {
	c.id++
	if c.id <= 0 {
		c.id = 1
	}
	return c.id
}

func (c *Client) write(id, typ int32, body string) error {
	buf := make([]byte, 14+len(body))
	binary.LittleEndian.PutUint32(buf[0:], uint32(10+len(body)))
	binary.LittleEndian.PutUint32(buf[4:], uint32(id))
	binary.LittleEndian.PutUint32(buf[8:], uint32(typ))
	copy(buf[12:], body)
	c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
	_, err := c.conn.Write(buf)
	return err
}

func (c *Client) read() (id, typ int32, body string, err error) {
	return c.readWithin(30 * time.Second)
}

func (c *Client) readWithin(d time.Duration) (id, typ int32, body string, err error) {
	c.conn.SetReadDeadline(time.Now().Add(d))
	var size int32
	if err = binary.Read(c.rd, binary.LittleEndian, &size); err != nil {
		return
	}
	if size < 10 || size > maxPayload+10 {
		return 0, 0, "", fmt.Errorf("RCON : paquet invalide (%d octets)", size)
	}
	b := make([]byte, size)
	if _, err = io.ReadFull(c.rd, b); err != nil {
		return
	}
	id = int32(binary.LittleEndian.Uint32(b[0:]))
	typ = int32(binary.LittleEndian.Uint32(b[4:]))
	body = string(b[8 : size-2])
	return
}
