package experiments

import (
	"math/rand/v2"
	"strings"
	"testing"
)

func twoVersions(guard string) *Round {
	return &Round{Goal: "page:/start", Guard: guard, Steps: []string{}, Versions: []*Version{{Key: "a", Name: "Today"}, {Key: "b", Name: "Price shown"}}}
}

// The number of visitors is the textbook one: 20% to 30% takes about 294 each.
func TestNeeded(t *testing.T) {
	if n := needed(0.2, 0.5, 1); n < 290 || n > 296 {
		t.Fatalf("20%% to 30%%: %d", n)
	}
	if n := needed(0.02, 0.5, 1); n < 3700 || n > 3900 {
		t.Fatalf("2%% to 3%%: %d", n)
	}
	if needed(0.2, 0.5, 3) <= needed(0.2, 0.5, 1) {
		t.Fatal("more versions need more visitors each")
	}
	if needed(0, 0.5, 1) != 0 || needed(0.8, 0.5, 1) != 0 {
		t.Fatal("nothing to compare with, or no room above")
	}
	if l := smallest(0.2, 300, 1); l != 0.5 {
		t.Fatalf("300 visitors find %v", l)
	}
}

// Over many made-up rounds the promises hold: two equal versions are called
// different about 1 time in 20, a real change of the planned size is found
// about 4 times in 5, and looking every hour hardly ever ends a fair round.
func TestVerdictsAreHonest(t *testing.T) {
	rnd := rand.New(rand.NewPCG(1, 2))
	draw := func(n int, p float64) (c Count) {
		c.Visitors = n
		for range n {
			if rnd.Float64() < p {
				c.Reached++
			}
		}
		return c
	}
	const rounds = 4000
	r := twoVersions("")
	n := needed(0.2, 0.5, 1)
	equal, found, alarms := 0, 0, 0
	for range rounds {
		if judge(r, [][]Count{{draw(n, 0.2), {}}, {draw(n, 0.2), {}}}).verdict != "none" {
			equal++
		}
		if judge(r, [][]Count{{draw(n, 0.2), {}}, {draw(n, 0.3), {}}}).verdict == "won" {
			found++
		}
		// One look a day over the round, as numbers grow.
		var a, b Count
		for range 14 {
			x, y := draw(n/14, 0.2), draw(n/14, 0.2)
			a.Visitors, a.Reached, b.Visitors, b.Reached = a.Visitors+x.Visitors, a.Reached+x.Reached, b.Visitors+y.Visitors, b.Reached+y.Reached
			if _, bad := alarm(r, [][]Count{{a, {}}, {b, {}}}); bad {
				alarms++
				break
			}
		}
	}
	if p := float64(equal) / rounds; p < 0.03 || p > 0.065 {
		t.Errorf("equal versions called different: %.3f", p)
	}
	if p := float64(found) / rounds; p < 0.77 || p > 0.84 {
		t.Errorf("a real change found: %.3f", p)
	}
	if p := float64(alarms) / rounds; p > 0.003 {
		t.Errorf("false alarms: %.4f", p)
	}
}

func TestJudge(t *testing.T) {
	for _, c := range []struct {
		name, guard, verdict, winner, says string
		tally                              [][]Count
	}{
		{"better", "", "won", "b", "“Price shown”: 30% of 300 visitors reached /start, against 20% of 300 with “Today” (+50%", [][]Count{{{300, 60}, {}}, {{300, 90}, {}}}},
		{"worse", "", "lost", "a", "-50%", [][]Count{{{300, 90}, {}}, {{300, 45}, {}}}},
		{"no difference", "", "none", "a", "by chance", [][]Count{{{300, 60}, {}}, {{300, 66}, {}}}},
		{"hardly anybody", "", "none", "a", "", [][]Count{{{300, 0}, {}}, {{300, 4}, {}}}},
		{"wins the goal, costs payments", bought, "lost", "a", "what must not drop did", [][]Count{{{1000, 200}, {1000, 60}}, {{1000, 300}, {1000, 30}}}},
		{"wins the goal, payments hold", bought, "won", "b", "", [][]Count{{{1000, 200}, {1000, 60}}, {{1000, 300}, {1000, 58}}}},
		{"one version loses visitors", "", "broken", "a", "should each have got", [][]Count{{{300, 60}, {}}, {{180, 60}, {}}}},
	} {
		o := judge(twoVersions(c.guard), c.tally)
		if o.verdict != c.verdict || o.winner != c.winner || !strings.Contains(o.why, c.says) {
			t.Errorf("%s: %+v", c.name, o)
		}
	}
	three := twoVersions("")
	three.Versions = append(three.Versions, &Version{Key: "c", Name: "Price and dates"})
	if o := judge(three, [][]Count{{{500, 100}, {}}, {{500, 150}, {}}, {{500, 190}, {}}}); o.verdict != "won" || o.winner != "c" {
		t.Errorf("the best of three: %+v", o)
	}
	if o := judge(three, [][]Count{{{500, 100}, {}}, {{500, 50}, {}}, {{500, 105}, {}}}); o.verdict != "none" {
		t.Errorf("one worse, one the same: %+v", o)
	}
	if o, bad := alarm(twoVersions(""), [][]Count{{{200, 60}, {}}, {{200, 10}, {}}}); !bad || o.verdict != "lost" || !strings.HasPrefix(o.why, "Ended early") {
		t.Errorf("harm: %+v %v", o, bad)
	}
	if _, bad := alarm(twoVersions(""), [][]Count{{{200, 10}, {}}, {{200, 60}, {}}}); bad {
		t.Error("doing far better must not end a round")
	}
}

func TestPlan(t *testing.T) {
	if e := plan(Count{2000, 400}, 28, 0.5, 2); !e.Possible || e.Weeks != 2 || e.Smallest <= 0 || e.Smallest > 0.25 {
		t.Errorf("a busy page: %+v", e)
	}
	if e := plan(Count{200, 6}, 28, 0.5, 2); e.Possible || e.Smallest < 1 || !strings.Contains(e.Why, "bolder") {
		t.Errorf("a quiet page: %+v", e)
	}
	if e := plan(Count{200, 0}, 28, 0.5, 2); e.Possible || !strings.Contains(e.Why, "nothing to compare") {
		t.Errorf("a goal nobody reached: %+v", e)
	}
}
