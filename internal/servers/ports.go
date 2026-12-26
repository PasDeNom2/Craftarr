package servers

import (
	"context"
	"errors"
	"net"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/craftarr/craftarr/v2/internal/docker"
	"github.com/craftarr/craftarr/v2/internal/store"
)

// Un port peut être pris par un programme de la machine sans que Docker s'en plaigne : sous Windows et macOS, Docker
// Desktop publie quand même celui du serveur, et les joueurs arrivent chez l'autre programme. Craftarr essaie donc de s'y
// connecter avant de le choisir et avant chaque démarrage. Seul le TCP se vérifie ainsi.

// ErrPortBusy : un port du serveur répond déjà, sur la machine, pour un autre programme.
var ErrPortBusy = errors.New("un de ses ports est déjà utilisé par un autre programme de la machine. Changez-le dans Réglages.")

const probeWait = 500 * time.Millisecond

// probe : un programme de la machine répond-il sur ce port ? (remplacé dans les tests)
var probe = func(ctx context.Context, port int) bool {
	host := machine()
	if host == "" {
		return false
	}
	open := func(p int) bool {
		c, err := (&net.Dialer{Timeout: probeWait}).DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(p)))
		if err == nil {
			c.Close()
		}
		return err == nil
	}
	return open(port) && !open(1) // un réseau où tout répond (VPN, antivirus) ne prouve rien
}

// machine : adresse de la machine vue de Craftarr. Docker Desktop lui donne un nom ; ailleurs, c'est la passerelle du
// conteneur.
var machine = sync.OnceValue(func() string {
	if _, err := os.Stat("/.dockerenv"); err != nil {
		return "127.0.0.1"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	ips, _ := net.DefaultResolver.LookupIP(ctx, "ip", "host.docker.internal")
	for _, ip := range ips {
		if ip.IsPrivate() { // un DNS menteur peut donner une adresse publique
			return ip.String()
		}
	}
	routes, _ := os.ReadFile("/proc/net/route")
	return gateway(string(routes))
})

// gateway : passerelle par défaut d'après /proc/net/route (adresses en hexadécimal, octets inversés).
func gateway(routes string) string {
	for _, l := range strings.Split(routes, "\n") {
		f := strings.Fields(l)
		if len(f) < 3 || f[1] != "00000000" {
			continue
		}
		if g, err := strconv.ParseUint(f[2], 16, 32); err == nil && g != 0 {
			return net.IPv4(byte(g), byte(g>>8), byte(g>>16), byte(g>>24)).String()
		}
	}
	return ""
}

// PortBusy : un programme étranger à Craftarr occupe-t-il ce port de la machine ? Entre serveurs, c'est la base qui
// veille : le port d'un conteneur de Craftarr ne compte pas (un serveur qui tourne garde l'ancien jusqu'au redémarrage).
func (m *Manager) PortBusy(ctx context.Context, port int) bool {
	if port == 0 || !probe(ctx, port) {
		return false
	}
	list, err := m.dk.ListContainers(ctx, label)
	return err != nil || !slices.ContainsFunc(list, func(c docker.ContainerSummary) bool {
		return slices.ContainsFunc(c.Ports, func(p docker.PublishedPort) bool { return p.PublicPort == port })
	})
}

// FreePort : premier port à partir de from que ni Craftarr ni un autre programme de la machine n'utilise.
func (m *Manager) FreePort(ctx context.Context, from int) (port int, err error) {
	for range 100 {
		if port, err = m.st.FreePort(ctx, from); err != nil || !m.PortBusy(ctx, port) {
			break
		}
		from = port + 1
	}
	return port, err
}

// portsFree attend que les ports du serveur soient libres : Docker met un instant à rendre ceux d'un conteneur arrêté.
func (m *Manager) portsFree(ctx context.Context, s *store.Server) bool {
	for inner, b := range portBindings(s) {
		port, _ := strconv.Atoi(b[0].HostPort)
		for i := 0; strings.HasSuffix(inner, "/tcp") && m.PortBusy(ctx, port); i++ {
			if i == 5 {
				return false
			}
			time.Sleep(500 * time.Millisecond)
		}
	}
	return true
}
