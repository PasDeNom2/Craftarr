package docker

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func frame(stream byte, s string) []byte {
	h := make([]byte, 8)
	h[0] = stream
	binary.BigEndian.PutUint32(h[4:], uint32(len(s)))
	return append(h, s...)
}

func TestLogsDemuxAndErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/version":
			w.Write([]byte(`{"ApiVersion":"1.41","MinAPIVersion":"1.12"}`))
		case !strings.HasPrefix(r.URL.Path, "/v1.41/"):
			w.WriteHeader(400)
		case strings.HasSuffix(r.URL.Path, "/containers/abc/logs"):
			w.Header().Set("Content-Type", "application/vnd.docker.multiplexed-stream")
			var b bytes.Buffer
			b.Write(frame(1, "ligne 1\nlig"))
			b.Write(frame(2, "ne 2\r\n"))
			w.Write(b.Bytes())
		case strings.HasSuffix(r.URL.Path, "/containers/nope/json"):
			w.WriteHeader(404)
			w.Write([]byte(`{"message":"No such container: nope"}`))
		}
	}))
	defer srv.Close()
	c, err := New("tcp://" + strings.TrimPrefix(srv.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	if err := c.Logs(context.Background(), "abc", 10, time.Time{}, func(_ time.Time, l string) { got = append(got, l) }); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "ligne 1" || got[1] != "ligne 2" {
		t.Fatalf("lignes : %q", got)
	}
	_, err = c.InspectContainer(context.Background(), "nope")
	if !errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), "No such container") {
		t.Fatalf("erreur 404 : %v", err)
	}
}

func TestSampleOf(t *testing.T) {
	var a, b statsJSON
	a.Read = time.Unix(100, 0)
	b.Read = time.Unix(102, 0)
	a.CPUStats.CPUUsage.TotalUsage, b.CPUStats.CPUUsage.TotalUsage = 1000, 1500
	a.CPUStats.SystemUsage, b.CPUStats.SystemUsage = 10000, 12000
	b.CPUStats.OnlineCPUs = 8
	b.MemoryStats.Usage, b.MemoryStats.Limit = 900, 4000
	b.MemoryStats.Stats = map[string]int64{"inactive_file": 100}
	a.Networks = map[string]struct {
		Rx int64 `json:"rx_bytes"`
		Tx int64 `json:"tx_bytes"`
	}{"eth0": {Rx: 0, Tx: 0}}
	b.Networks = map[string]struct {
		Rx int64 `json:"rx_bytes"`
		Tx int64 `json:"tx_bytes"`
	}{"eth0": {Rx: 2000, Tx: 400}}
	s := sampleOf(&a, &b)
	if s.CPU != 0.25 || s.Cores != 8 || s.Mem != 800 || s.MemLimit != 4000 || s.Rx != 1000 || s.Tx != 200 {
		t.Fatalf("%+v", s)
	}
}

func TestPickAPI(t *testing.T) {
	for _, c := range [][3]string{{"1.41", "1.12", "1.41"}, {"1.43", "1.12", "1.43"}, {"1.47", "1.24", "1.43"}, {"1.52", "1.44", "1.44"}, {"", "", "1.43"}} {
		if got := pickAPI(c[0], c[1]); got != c[2] {
			t.Errorf("démon %s (min %s) : %s, attendu %s", c[0], c[1], got, c[2])
		}
	}
}
