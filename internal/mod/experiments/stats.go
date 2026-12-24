package experiments

import (
	"fmt"
	"math"
	"strings"
)

// The arithmetic. A round is planned before it starts: from how many visitors
// reach the goal today and the smallest change worth finding follows how many
// visitors each version needs. The verdict is worked out once, when they came.
// Looking every day and stopping at the first good day would find a winner in
// two identical versions about one time in four.

const (
	wrongly = 0.05   // chance to call two equal versions different
	zFinds  = 0.8416 // an 80% chance to find a change of the size asked for
	// maxWeeks bounds a round: visitors, seasons and the site itself change.
	maxWeeks = 12
	// zAlarm ends a round early when a version does this much worse: about 1
	// in 30,000, so that looking every hour raises no false alarm.
	zAlarm = 4.0
)

func quantile(p float64) float64 { return math.Sqrt2 * math.Erfinv(2*p-1) }

// needed is how many visitors each version needs to find a change of lift
// (0.5: half as many again) from rate, with others versions tried against today's.
func needed(rate, lift float64, others int) int {
	b := rate * (1 + lift)
	if rate <= 0 || lift <= 0 || b >= 1 {
		return 0
	}
	mid := (rate + b) / 2
	z := quantile(1-wrongly/float64(others)/2)*math.Sqrt(2*mid*(1-mid)) + zFinds*math.Sqrt(rate*(1-rate)+b*(1-b))
	return int(math.Ceil(z * z / (b - rate) / (b - rate)))
}

// smallest is the smallest lift that n visitors a version can find, rounded up
// to 5%; 0 when none can.
func smallest(rate float64, n float64, others int) float64 {
	for l := 5; l <= 1000; l += 5 {
		if k := needed(rate, float64(l)/100, others); k > 0 && float64(k) <= n {
			return float64(l) / 100
		}
	}
	return 0
}

// Count is how many of a version's visitors reached a measure.
type Count struct{ Visitors, Reached int }

func (c Count) rate() float64 {
	if c.Visitors == 0 {
		return 0
	}
	return float64(c.Reached) / float64(c.Visitors)
}

// diff is how b compares to a.
type diff struct {
	z         float64 // standard errors; 0 when too few reached it to say
	change    float64 // -0.2: a fifth fewer
	low, high float64 // where the change likely is
	known     bool    // change, low and high can be worked out
}

func compare(a, b Count, others int) (d diff) {
	n := float64(a.Visitors + b.Visitors)
	if a.Visitors == 0 || b.Visitors == 0 {
		return d
	}
	p := float64(a.Reached+b.Reached) / n
	least := math.Min(float64(a.Visitors), float64(b.Visitors))
	if least*p >= 5 && least*(1-p) >= 5 { // fewer: the curve doesn't hold
		d.z = (b.rate() - a.rate()) / math.Sqrt(p*(1-p)*(1/float64(a.Visitors)+1/float64(b.Visitors)))
	}
	if a.Reached > 0 && b.Reached > 0 {
		r := b.rate() / a.rate()
		w := quantile(1-wrongly/float64(others)/2) * math.Sqrt((1-a.rate())/float64(a.Reached)+(1-b.rate())/float64(b.Reached))
		d.known, d.change, d.low, d.high = true, r-1, r*math.Exp(-w)-1, r*math.Exp(w)-1
	}
	return d
}

// uneven reports whether visitors were not shared out evenly, which chance
// does not do: a version that breaks the page, say. Its numbers mean nothing.
func uneven(counts []Count) bool {
	total := 0
	for _, c := range counts {
		total += c.Visitors
	}
	share := 1 / float64(len(counts))
	for _, c := range counts {
		if sd := math.Sqrt(float64(total) * share * (1 - share)); total >= 100 && math.Abs(float64(c.Visitors)-float64(total)*share) > zAlarm*sd {
			return true
		}
	}
	return false
}

// outcome is a verdict and what it rests on.
type outcome struct {
	verdict, winner, why string
}

// judge reaches the verdict of a round's counts: tally[version][measure], with
// the goal first and the guard second.
func judge(r *Round, tally [][]Count) outcome {
	first := r.Versions[0].Key
	goals := column(tally, 0)
	if uneven(goals) {
		return outcome{"broken", first, "The versions should each have got about as many visitors, and got " + shares(r, goals) + ". One of them probably breaks the page or its script for some people, so the numbers can't be compared."}
	}
	others := len(r.Versions) - 1
	line := quantile(1 - wrongly/float64(others)/2)
	best, worse, dropped := -1, 0, -1
	for i := 1; i <= others; i++ {
		z := compare(goals[0], goals[i], others).z
		fell := r.Guard != "" && compare(tally[0][1], tally[i][1], others).z < -quantile(1-wrongly)
		switch {
		case fell:
			worse++
			if z > line {
				dropped = i
			}
		case z > line && (best < 0 || goals[i].rate() > goals[best].rate()):
			best = i
		case z < -line:
			worse++
		}
	}
	switch {
	case best > 0:
		return outcome{"won", r.Versions[best].Key, r.say(best, goals, r.Goal)}
	case dropped > 0:
		g := column(tally, 1)
		return outcome{"lost", first, r.say(dropped, goals, r.Goal) + " But what must not drop did: " + r.say(dropped, g, r.Guard)}
	case worse == others:
		why := []string{}
		for i := 1; i <= others; i++ {
			if g := column(tally, 1); r.Guard != "" && compare(g[0], g[i], others).z < -quantile(1-wrongly) {
				why = append(why, r.say(i, g, r.Guard))
			} else {
				why = append(why, r.say(i, goals, r.Goal))
			}
		}
		return outcome{"lost", first, strings.Join(why, " ")}
	}
	why := []string{}
	for i := 1; i <= others; i++ {
		why = append(why, r.say(i, goals, r.Goal))
	}
	return outcome{"none", first, strings.Join(why, " ") + " A gap that size comes up by chance too often to count."}
}

// alarm ends a round before its time: a version that does far worse should not
// stay up for weeks. Doing far better ends nothing.
func alarm(r *Round, tally [][]Count) (outcome, bool) {
	goals := column(tally, 0)
	if uneven(goals) {
		return judge(r, tally), true
	}
	for i := 1; i < len(tally); i++ {
		for m, name := range []string{r.Goal, r.Guard} {
			c := column(tally, m)
			if name != "" && c[i].Visitors >= 50 && compare(c[0], c[i], 1).z < -zAlarm {
				return outcome{"lost", r.Versions[0].Key, "Ended early, because a version did far worse. " + r.say(i, c, name)}, true
			}
		}
	}
	return outcome{}, false
}

func column(tally [][]Count, m int) []Count {
	out := make([]Count, len(tally))
	for i := range tally {
		if m < len(tally[i]) {
			out[i] = tally[i][m]
		}
	}
	return out
}

// say compares a version with today's in a sentence.
func (r *Round) say(i int, c []Count, measure string) string {
	s := fmt.Sprintf("“%s”: %s of %d visitors reached %s, against %s of %d with “%s”", r.Versions[i].Name, percent(c[i].rate()), c[i].Visitors, spoken(measure),
		percent(c[0].rate()), c[0].Visitors, r.Versions[0].Name)
	if d := compare(c[0], c[i], len(c)-1); d.known {
		s += fmt.Sprintf(" (%s, likely between %s and %s)", signed(d.change), signed(d.low), signed(d.high))
	}
	return s + "."
}

func shares(r *Round, c []Count) string {
	out := []string{}
	for i, v := range r.Versions {
		out = append(out, fmt.Sprintf("%d (“%s”)", c[i].Visitors, v.Name))
	}
	return strings.Join(out, " and ")
}

// spoken is a measure in words.
func spoken(m string) string {
	switch {
	case m == signedUp:
		return "a sign-up"
	case m == bought:
		return "a payment"
	case strings.HasPrefix(m, "page:"):
		return strings.TrimPrefix(m, "page:")
	}
	return "“" + m + "”"
}

func percent(f float64) string {
	if f > 0 && f < 0.1 {
		return fmt.Sprintf("%.1f%%", 100*f)
	}
	return fmt.Sprintf("%.0f%%", 100*f)
}

func signed(f float64) string { return fmt.Sprintf("%+.0f%%", 100*f) }
