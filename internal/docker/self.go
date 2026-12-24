package docker

import (
	"context"
	"os"
	"strings"
	"time"
)

// Self décrit le conteneur dans lequel tourne Craftarr (erreur hors de Docker).
func (c *Client) Self(ctx context.Context) (*ContainerJSON, error) {
	h, err := os.Hostname() // identifiant court du conteneur, sauf nom d'hôte imposé
	if err != nil {
		return nil, err
	}
	return c.InspectContainer(ctx, h)
}

// HostPath renvoie le chemin, vu de l'hôte, du dossier monté dans Craftarr sur target ; vide s'il est introuvable.
// Il est toujours juste (Linux, Docker Desktop, dossier déplacé), contrairement à une variable d'environnement.
// Le proxy de la socket démarre en même temps que Craftarr : quelques essais lui laissent le temps de répondre.
func (c *Client) HostPath(ctx context.Context, target string) string {
	for i := 0; i < 10; i++ {
		me, err := c.Self(ctx)
		if err == nil {
			return me.MountSource(target)
		}
		if strings.HasPrefix(err.Error(), "docker ") || ctx.Err() != nil { // Docker a répondu : ce n'est pas un conteneur
			return ""
		}
		select {
		case <-ctx.Done():
			return ""
		case <-time.After(500 * time.Millisecond):
		}
	}
	return ""
}

// MountSource : chemin hôte du montage posé sur target.
func (j *ContainerJSON) MountSource(target string) string {
	for _, m := range j.Mounts {
		if m.Destination == target {
			return m.Source
		}
	}
	return ""
}
