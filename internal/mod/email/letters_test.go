package email

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shiptiffin/tiffin/internal/letter"
)

// fakeRoom answers for the mailroom.
type fakeRoom struct {
	mu    sync.Mutex
	why   string
	err   error
	asked int
	heard []string
}

func (f *fakeRoom) MayLeave(context.Context, string, string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked++
	return f.why, f.err
}

func (f *fakeRoom) Heard(_ context.Context, project, id, address, event string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.heard = append(f.heard, event+" "+address)
	return f.err
}

func (f *fakeRoom) set(why string, err error) {
	f.mu.Lock()
	f.why, f.err = why, err
	f.mu.Unlock()
}

const id1, id2, id3, id4 = "msg_01MBG945G0NN8QJW186P343D61", "msg_01MBG945G0NN8QJW186P343D62", "msg_01MBG945G0NN8QJW186P343D63", "msg_01MBG945G0NN8QJW186P343D64"

func TestSendOnce(t *testing.T) {
	r := newRig(t)
	s := sinkRelay(t, r, ProviderSendGrid)
	room := &fakeRoom{}
	SetMailroom(room)
	msg := Message{To: []string{"ann@inbox.dev"}, Subject: "Hello", Text: "Hi", HTML: "<p>Hi</p>", Headers: map[string]string{"List-Unsubscribe": "<https://x.test/stop>", "List-Unsubscribe-Post": "List-Unsubscribe=One-Click"}}
	once := func(id string) *Result {
		t.Helper()
		res, err := SendOnce(r.ctx, r.p, "shop", id, msg)
		if err != nil || res.ID != id {
			t.Fatalf("%+v %v", res, err)
		}
		return res
	}
	is := func(id, want string) func() bool {
		return func() bool { st, _ := Standing(r.ctx, r.p, "shop", id); return st == want }
	}
	once(id1)
	waitFor(t, "sent", is(id1, StatusSent))
	if res := once(id1); res.Status != StatusSent {
		t.Errorf("again: %+v", res)
	}
	time.Sleep(100 * time.Millisecond)
	if s.count() != 1 {
		t.Fatalf("%d went out", s.count())
	}
	for _, want := range []string{`"clicktrack":{"settings":{"enable":0}}`, `"subscriptiontrack":{"settings":{"enable":0}}`, "List-Unsubscribe-Post: List-Unsubscribe=One-Click"} {
		if !strings.Contains(strings.ReplaceAll(s.got[0], "\r\n ", ""), want) {
			t.Errorf("no %s in\n%s", want, s.got[0])
		}
	}

	// They said no while it waited.
	room.set("They unsubscribed.", nil)
	once(id2)
	waitFor(t, "left out", is(id2, StatusSuppressed))
	if _, why := Standing(r.ctx, r.p, "shop", id2); why != "They unsubscribed." {
		t.Error(why)
	}
	// The mailroom can't say: it is held, and other mail is not.
	room.set("", errors.New("the database is starting"))
	once(id3)
	if _, err := Send(r.ctx, r.p, "shop", Message{To: []string{"bob@inbox.dev"}, Subject: "Sign in", Text: "x"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the sign-in link", func() bool { return s.count() == 2 })
	if !is(id3, StatusQueued)() {
		t.Error("not held")
	}
	room.set("", nil)
	if _, err := r.p.DB.SQL().Exec(`UPDATE email_messages SET next_at = ? WHERE id = ?`, ts(time.Now()), id3); err != nil {
		t.Fatal(err)
	}
	mod.kick()
	waitFor(t, "released", is(id3, StatusSent))

	// The mail service took it and hung up: it may have arrived.
	s.mu.Lock()
	s.cut = true
	s.mu.Unlock()
	once(id4)
	waitFor(t, "given up", is(id4, StatusFailed))
	if _, why := Standing(r.ctx, r.p, "shop", id4); !strings.Contains(why, "may have arrived") {
		t.Error(why)
	}
	n := s.count()
	time.Sleep(300 * time.Millisecond)
	if s.count() != n {
		t.Error("sent twice")
	}
	// The same with mail people must get is tried again.
	if _, err := Send(r.ctx, r.p, "shop", Message{To: []string{"bob@inbox.dev"}, Subject: "Receipt", Text: "x"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "tried again", func() bool { return s.count() >= n+2 })
	if st, _ := Standing(r.ctx, r.p, "shop", "msg_00000000000000000000000000"); st != "" {
		t.Error(st)
	}
}

// Stopped in the middle of handing it over: nobody knows, so not again.
func TestCutShort(t *testing.T) {
	r := newRig(t)
	SetMailroom(&fakeRoom{err: errors.New("wait")})
	s := sinkRelay(t, r, ProviderOther)
	if _, err := SendOnce(r.ctx, r.p, "shop", id1, Message{To: []string{"ann@inbox.dev"}, Subject: "x", Text: "x"}); err != nil {
		t.Fatal(err)
	}
	if err := markTrying(r.ctx, r.p.DB.SQL(), id1); err != nil {
		t.Fatal(err)
	}
	SetMailroom(&fakeRoom{})
	if _, err := r.p.DB.SQL().Exec(`UPDATE email_messages SET last_error = ?, next_at = ? WHERE id = ?`, trying, ts(time.Now()), id1); err != nil {
		t.Fatal(err)
	}
	mod.kick()
	waitFor(t, "given up", func() bool { st, _ := Standing(r.ctx, r.p, "shop", id1); return st == StatusFailed })
	if s.count() != 0 {
		t.Error("sent")
	}
}

func TestWords(t *testing.T) {
	r := newRig(t)
	res, err := Send(r.ctx, r.p, "shop", Message{To: []string{"ann@example.com"}, Subject: "Hi {name|there}", Words: "Your code is **{code}**.\n\n[Open](/x)", Values: map[string]string{"code": "[1](http://evil.test)"}})
	if err != nil {
		t.Fatal(err)
	}
	rec, err := getRecord(r.ctx, r.p.DB.SQL(), "shop", res.ID)
	if err != nil || rec.Subject != "Hi there" {
		t.Fatalf("%+v %v", rec, err)
	}
	for want, msg := range map[string]Message{
		"not both":                {Subject: "x", Words: "x", Text: "x"},
		"fill in words":           {Subject: "x", Text: "x", Values: map[string]string{"a": "b"}},
		"nothing to put in {who}": {Subject: "x", Words: "{who}"},
	} {
		msg.To = []string{"ann@example.com"}
		if _, err := Send(r.ctx, r.p, "shop", msg); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v, want %s", err, want)
		}
	}
	if _, err := Send(r.ctx, r.p, "shop", Message{To: []string{"ann@example.com"}, Subject: "x", Letter: &letter.Letter{Words: "Hello"}}); err != nil {
		t.Error(err)
	}
}
