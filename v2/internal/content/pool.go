package content

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"
)

// UserAgent : les API publiques (Modrinth) demandent d'identifier l'application. ASCII uniquement : avec un accent,
// CurseForge répond 400 sur les fiches et les fichiers (mais pas sur la recherche).
const UserAgent = "craftarr/2 (self-hosted Minecraft server manager)"

// Pool : téléchargements en flux continu, 16 au total et 6 par hôte. Chaque fichier prend la première
// place libre : pas de lots qui attendent leur fichier le plus lent.
type Pool struct {
	HTTP   *http.Client
	global chan struct{}
	mu     sync.Mutex
	hosts  map[string]chan struct{}
	stall  time.Duration
}

func NewPool() *Pool {
	tr := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:     true,
		MaxIdleConnsPerHost:   6,
		IdleConnTimeout:       60 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	}
	return &Pool{HTTP: &http.Client{Transport: tr}, global: make(chan struct{}, 16), hosts: map[string]chan struct{}{}, stall: 60 * time.Second}
}

func (p *Pool) hostSem(u string) chan struct{} {
	h := u
	if pu, err := url.Parse(u); err == nil {
		h = pu.Host
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	s := p.hosts[h]
	if s == nil {
		s = make(chan struct{}, 6)
		p.hosts[h] = s
	}
	return s
}

var errRangeIgnored = errors.New("reprise refusée par le serveur")

// HTTPError : réponse HTTP en erreur.
type HTTPError struct {
	URL    string
	Status int
}

func (e *HTTPError) Error() string { return fmt.Sprintf("%s : HTTP %d", e.URL, e.Status) }

// Get écrit le contenu de u dans w à partir de l'octet offset (requête Range). Trois tentatives, chacune
// reprenant où la précédente s'est arrêtée. Renvoie le nombre d'octets écrits.
func (p *Pool) Get(ctx context.Context, u string, offset int64, w io.Writer, progress func(int64)) (int64, error) {
	hs := p.hostSem(u)
	select {
	case p.global <- struct{}{}:
	case <-ctx.Done():
		return 0, ctx.Err()
	}
	defer func() { <-p.global }()
	select {
	case hs <- struct{}{}:
	case <-ctx.Done():
		return 0, ctx.Err()
	}
	defer func() { <-hs }()

	var total int64
	var err error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return total, ctx.Err()
			case <-time.After(time.Duration(attempt) * 2 * time.Second):
			}
		}
		var n int64
		n, err = p.once(ctx, u, offset+total, w, progress)
		total += n
		var he *HTTPError
		if err == nil || errors.Is(err, errRangeIgnored) || ctx.Err() != nil || (errors.As(err, &he) && he.Status < 500 && he.Status != 429) {
			return total, err
		}
	}
	return total, err
}

func (p *Pool) once(ctx context.Context, u string, offset int64, w io.Writer, progress func(int64)) (int64, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", UserAgent)
	if offset > 0 {
		req.Header.Set("Range", "bytes="+strconv.FormatInt(offset, 10)+"-")
	}
	resp, err := p.HTTP.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	switch {
	case offset > 0 && resp.StatusCode == http.StatusOK:
		return 0, errRangeIgnored
	case offset > 0 && resp.StatusCode == http.StatusRequestedRangeNotSatisfiable:
		return 0, errRangeIgnored
	case resp.StatusCode >= 300:
		return 0, &HTTPError{URL: u, Status: resp.StatusCode}
	}
	// flux bloqué : sans octet pendant p.stall, la requête est annulée (puis reprise)
	t := time.AfterFunc(p.stall, cancel)
	defer t.Stop()
	buf := make([]byte, 64<<10)
	var n int64
	for {
		k, rerr := resp.Body.Read(buf)
		if k > 0 {
			t.Reset(p.stall)
			if _, werr := w.Write(buf[:k]); werr != nil {
				return n, werr
			}
			n += int64(k)
			if progress != nil {
				progress(int64(k))
			}
		}
		if rerr == io.EOF {
			return n, nil
		}
		if rerr != nil {
			return n, rerr
		}
	}
}

// JSON : requête d'API (GET ou POST) décodée dans out. headers : clé d'API…
func (p *Pool) JSON(ctx context.Context, method, u string, body io.Reader, headers map[string]string, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", UserAgent)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := p.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		return &HTTPError{URL: u, Status: resp.StatusCode}
	}
	return decodeJSON(io.LimitReader(resp.Body, 64<<20), out)
}
