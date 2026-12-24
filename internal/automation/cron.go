package automation

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Cron : expression à 5 champs (minute heure jour-du-mois mois jour-de-la-semaine), évaluée dans le
// fuseau de l'instance. Champs : *, valeurs, listes (a,b), plages (a-b), pas (*/n, a-b/n).
// Jour de la semaine : 0 ou 7 = dimanche. Comme cron, si jour-du-mois et jour-de-la-semaine sont tous
// deux restreints, l'un OU l'autre suffit.
type Cron struct {
	min, hour, dom, mon, dow uint64
	domStar, dowStar         bool
}

var cronNames = []string{"minute", "heure", "jour du mois", "mois", "jour de la semaine"}

func ParseCron(expr string) (*Cron, error) {
	f := strings.Fields(expr)
	if len(f) != 5 {
		return nil, errors.New("5 champs attendus : minute heure jour mois jour-de-la-semaine")
	}
	bounds := [5][2]int{{0, 59}, {0, 23}, {1, 31}, {1, 12}, {0, 7}}
	var masks [5]uint64
	for i, field := range f {
		m, err := cronField(field, bounds[i][0], bounds[i][1])
		if err != nil {
			return nil, fmt.Errorf("%s : %w", cronNames[i], err)
		}
		masks[i] = m
	}
	if masks[4]&(1<<7) != 0 { // 7 = dimanche
		masks[4] |= 1
	}
	return &Cron{min: masks[0], hour: masks[1], dom: masks[2], mon: masks[3], dow: masks[4] &^ (1 << 7),
		domStar: f[2] == "*", dowStar: f[4] == "*"}, nil
}

func cronField(s string, lo, hi int) (uint64, error) {
	var mask uint64
	for _, part := range strings.Split(s, ",") {
		step := 1
		if i := strings.IndexByte(part, '/'); i >= 0 {
			n, err := strconv.Atoi(part[i+1:])
			if err != nil || n < 1 || n > hi {
				return 0, fmt.Errorf("pas invalide « %s »", part)
			}
			step, part = n, part[:i]
		}
		a, b := lo, hi
		switch {
		case part == "*":
		case strings.Contains(part, "-"):
			x, y, _ := strings.Cut(part, "-")
			var err1, err2 error
			a, err1 = strconv.Atoi(x)
			b, err2 = strconv.Atoi(y)
			if err1 != nil || err2 != nil {
				return 0, fmt.Errorf("plage invalide « %s »", part)
			}
		default:
			n, err := strconv.Atoi(part)
			if err != nil {
				return 0, fmt.Errorf("valeur invalide « %s »", part)
			}
			a, b = n, n
			if step > 1 { // « 5/15 » : de 5 à la fin, tous les 15
				b = hi
			}
		}
		if a < lo || b > hi || a > b {
			return 0, fmt.Errorf("« %s » hors de %d-%d", part, lo, hi)
		}
		for v := a; v <= b; v += step {
			mask |= 1 << v
		}
	}
	return mask, nil
}

func (c *Cron) dayOK(t time.Time) bool {
	dom := c.dom&(1<<t.Day()) != 0
	dow := c.dow&(1<<int(t.Weekday())) != 0
	switch {
	case c.domStar && c.dowStar:
		return true
	case c.domStar:
		return dow
	case c.dowStar:
		return dom
	}
	return dom || dow
}

// after garantit que n est après t : quand minuit n'existe pas (passage à l'heure d'été à cette heure-là),
// time.Date peut renvoyer un instant de la veille.
func after(t, n time.Time) time.Time {
	for !n.After(t) {
		n = n.Add(time.Hour)
	}
	return n
}

// Next : première minute strictement après ref qui correspond (zéro si aucune dans les 4 ans).
func (c *Cron) Next(ref time.Time, loc *time.Location) time.Time {
	t := ref.In(loc).Truncate(time.Minute).Add(time.Minute)
	limit := t.AddDate(4, 0, 0)
	for t.Before(limit) {
		if c.mon&(1<<int(t.Month())) == 0 {
			t = after(t, time.Date(t.Year(), t.Month()+1, 1, 0, 0, 0, 0, loc))
			continue
		}
		if !c.dayOK(t) {
			t = after(t, time.Date(t.Year(), t.Month(), t.Day()+1, 0, 0, 0, 0, loc))
			continue
		}
		if c.hour&(1<<t.Hour()) == 0 {
			t = t.Add(time.Duration(60-t.Minute()) * time.Minute) // durée réelle : passe les changements d'heure
			continue
		}
		if c.min&(1<<t.Minute()) == 0 {
			t = t.Add(time.Minute)
			continue
		}
		return t
	}
	return time.Time{}
}

// MinGap : plus petit écart entre deux échéances sur les deux prochains jours (contrôle « trop fréquent »).
func (c *Cron) MinGap(from time.Time, loc *time.Location) time.Duration {
	gap := time.Duration(1<<63 - 1)
	prev := c.Next(from, loc)
	for i := 0; i < 200 && !prev.IsZero(); i++ {
		n := c.Next(prev, loc)
		if n.IsZero() || n.Sub(from) > 48*time.Hour {
			break
		}
		gap = min(gap, n.Sub(prev))
		prev = n
	}
	return gap
}
