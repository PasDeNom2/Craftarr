package servers

// ring : tampon circulaire des dernières lignes de console, numérotées (seq croissant, jamais réutilisé).
type ring struct {
	lines []string
	start int    // index de la plus ancienne ligne
	n     int    // lignes présentes
	seq   uint64 // numéro de la dernière ligne ajoutée
}

func newRing(size int) *ring { return &ring{lines: make([]string, size)} }

func (r *ring) add(line string) uint64 {
	if r.n < len(r.lines) {
		r.lines[(r.start+r.n)%len(r.lines)] = line
		r.n++
	} else {
		r.lines[r.start] = line
		r.start = (r.start + 1) % len(r.lines)
	}
	r.seq++
	return r.seq
}

// since renvoie les lignes de numéro > after, et le numéro de la première ligne renvoyée.
func (r *ring) since(after uint64) (first uint64, out []string) {
	oldest := r.seq - uint64(r.n) + 1
	if after+1 > oldest {
		oldest = after + 1
	}
	if oldest > r.seq {
		return r.seq + 1, nil
	}
	skip := int(oldest - (r.seq - uint64(r.n) + 1))
	out = make([]string, 0, r.n-skip)
	for i := skip; i < r.n; i++ {
		out = append(out, r.lines[(r.start+i)%len(r.lines)])
	}
	return oldest, out
}
