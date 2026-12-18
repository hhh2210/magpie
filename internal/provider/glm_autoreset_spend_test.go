package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/testenv"
)

const (
	glmQuotaPath = "/api/monitor/usage/quota/limit"
	glmListPath  = "/api/biz/customer-package-reset/list"
	glmUsePath   = "/api/biz/customer-package-reset/use"
)

// glmVendor is a fake BigModel whose five-hour window is used up until a
// card is spent, and reads so for stale more looks after that.
type glmVendor struct {
	p    Provider
	ends time.Time // of the used-up window

	mu                  sync.Mutex
	stale               int
	spent, looks, after int                                               // cards spent, looks at the quota, those after a spend
	onUse               func(w http.ResponseWriter, r *http.Request) bool // true: answered, no card spent

	onQuota, onList func()      // set before the first request
	useDown         atomic.Bool // nothing listens where the card is spent
}

func (v *glmVendor) use(f func(w http.ResponseWriter, r *http.Request) bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.onUse = f
}

func newGLMVendor(t *testing.T) *glmVendor {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	v := &glmVendor{
		p:    Provider{ID: "glm-spend", Name: "GLM", Chat: "https://open.bigmodel.cn/api/coding/paas/v4", Key: "test-" + t.Name()},
		ends: time.Now().Add(time.Hour).Truncate(time.Millisecond),
	}
	srv := httptest.NewServer(v)
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	down := &url.URL{Scheme: "http", Host: testenv.DeadAddr(t)}
	old := http.DefaultClient.Transport
	http.DefaultClient.Transport = glmRouteTransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == glmUsePath && v.useDown.Load() {
			return glmResetTransport{down, http.DefaultTransport}.RoundTrip(r)
		}
		return glmResetTransport{u, http.DefaultTransport}.RoundTrip(r)
	})
	t.Cleanup(func() { http.DefaultClient.Transport = old })
	t.Cleanup(GLMRecoveryWaitsForTest(0, time.Millisecond, time.Millisecond, time.Millisecond))
	if err := SetGLMAutoReset(v.p, true); err != nil {
		t.Fatal(err)
	}
	return v
}

type glmRouteTransport func(*http.Request) (*http.Response, error)

func (f glmRouteTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func (v *glmVendor) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case glmQuotaPath:
		if v.onQuota != nil {
			v.onQuota()
		}
		v.mu.Lock()
		defer v.mu.Unlock()
		v.looks++
		used := 100
		if v.spent > 0 {
			v.after++
			if v.after > v.stale {
				used = 0
			}
		}
		fmt.Fprintf(w, `{"success":true,"data":{"limits":[{"type":"TOKENS_LIMIT","unit":3,"number":5,"percentage":%d,"nextResetTime":%d}]}}`, used, v.ends.UnixMilli())
	case glmListPath:
		if v.onList != nil {
			v.onList()
		}
		fmt.Fprint(w, `{"code":200,"data":{"fiveHourResets":[{"recordId":12,"grantType":"GLOBAL","available":true,"expireTime":"2099-12-22 23:59:59"}]}}`)
	case glmUsePath:
		v.mu.Lock()
		answer := v.onUse
		v.mu.Unlock()
		if answer != nil && answer(w, r) {
			return
		}
		v.mu.Lock()
		v.spent++
		v.mu.Unlock()
		fmt.Fprint(w, `{"code":200,"success":true,"data":12}`)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (v *glmVendor) counts() (spent, after int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.spent, v.after
}

func (v *glmVendor) state(t *testing.T) glmResetState {
	t.Helper()
	_, path, err := glmResetLocation(v.p)
	if err != nil {
		t.Fatal(err)
	}
	s, err := readGLMReset(path)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// The quota can read used up for a moment after the vendor took the card:
// it is looked at again until it has room, and the request goes through.
func TestGLMAutoResetWaitsForTheQuota(t *testing.T) {
	v := newGLMVendor(t)
	v.stale = 2
	out, err := AutoUseGLMReset(context.Background(), v.p)
	if err != nil || out != (ResetOutcome{Code: "reset", Windows: 1}) {
		t.Fatalf("outcome %+v, %v; want a confirmed reset", out, err)
	}
	if spent, after := v.counts(); spent != 1 || after != 3 {
		t.Fatalf("spent %d, looked %d times after it; want 1 and 3, the third the first with room", spent, after)
	}
	if used, err := GLMResetsUsed(v.p); err != nil || len(used) != 1 || used[0].Unconfirmed || used[0].Window != GLMFiveHour {
		t.Fatalf("kept as used: %+v, %v", used, err)
	}
}

// A card the vendor said it took is spent though the quota never reads so:
// it is told as a reset not confirmed, kept as one, and no second follows.
func TestGLMAutoResetQuotaStaysFull(t *testing.T) {
	v := newGLMVendor(t)
	v.stale = 1000
	out, err := AutoUseGLMReset(context.Background(), v.p)
	if err != nil || out != (ResetOutcome{Code: "reset", Windows: 1, Unconfirmed: true}) {
		t.Fatalf("outcome %+v, %v; want a reset marked unconfirmed", out, err)
	}
	if _, after := v.counts(); after != len(glmRecoveryWaits) {
		t.Fatalf("looked %d times after the spend, want %d", after, len(glmRecoveryWaits))
	}
	if used, err := GLMResetsUsed(v.p); err != nil || len(used) != 1 || !used[0].Unconfirmed {
		t.Fatalf("kept as used: %+v, %v", used, err)
	}
	if out, err := AutoUseGLMReset(context.Background(), v.p); err != nil || out.Code != "" {
		t.Fatalf("asked again in the same window: %+v, %v", out, err)
	}
	if spent, _ := v.counts(); spent != 1 {
		t.Fatalf("spent %d cards, want 1", spent)
	}
}

// Requests that all find the quota used up at once, nothing reserved yet,
// spend one card between them, and all go through on it. Each is held at
// its first look at the quota until every one has begun, so without the
// file lock they all get past the reservation before any is made.
func TestGLMAutoResetSimultaneous(t *testing.T) {
	v := newGLMVendor(t)
	const n = 8
	open := make(chan struct{})
	v.onQuota = func() { <-open }
	var begun, done sync.WaitGroup
	outs, errs := make([]ResetOutcome, n), make([]error, n)
	for i := range n {
		begun.Add(1)
		done.Add(1)
		go func() {
			defer done.Done()
			begun.Done()
			outs[i], errs[i] = AutoUseGLMReset(context.Background(), v.p)
		}()
	}
	begun.Wait()
	time.Sleep(300 * time.Millisecond)
	close(open)
	done.Wait()
	if spent, _ := v.counts(); spent != 1 {
		t.Fatalf("%d requests at once spent %d cards, want 1", n, spent)
	}
	for i := range n {
		if errs[i] != nil || outs[i].Code != "reset" {
			t.Errorf("request %d: %+v, %v; want the reset it waited for", i, outs[i], errs[i])
		}
	}
}

// A card that certainly wasn't spent gives the window back, to be tried
// again after a pause; one that may have been keeps it to its end.
func TestGLMAutoResetReservation(t *testing.T) {
	say := func(status int, body string) func(http.ResponseWriter, *http.Request) bool {
		return func(w http.ResponseWriter, _ *http.Request) bool {
			w.WriteHeader(status)
			fmt.Fprint(w, body)
			return true
		}
	}
	for _, c := range []struct {
		name    string
		down    bool
		use     func(http.ResponseWriter, *http.Request) bool
		release bool
	}{
		{name: "connection refused", down: true, release: true},
		{name: "vendor refuses, 200", use: say(200, `{"code":1234,"msg":"重置卡不可用","success":false}`), release: true},
		{name: "vendor refuses, 400", use: say(400, `{"code":400,"msg":"参数错误"}`), release: true},
		{name: "key refused, no words", use: say(401, ``), release: true},
		{name: "server error", use: say(502, ``)},
		{name: "server error in a 200", use: say(200, `{"code":500,"msg":"系统异常"}`)},
		{name: "timed out there", use: say(408, ``)},
		{name: "conflict", use: say(409, `{"code":409,"msg":"处理中"}`)},
		{name: "unreadable answer", use: say(200, `<html>`)},
		{name: "cut off after it was sent", use: func(w http.ResponseWriter, _ *http.Request) bool {
			c, _, err := w.(http.Hijacker).Hijack()
			if err == nil {
				c.Close()
			}
			return true
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			v := newGLMVendor(t)
			v.useDown.Store(c.down)
			v.use(c.use)
			if out, err := AutoUseGLMReset(context.Background(), v.p); err == nil || out.Code != "" {
				t.Fatalf("outcome %+v, %v; want an error", out, err)
			}
			s := v.state(t)
			if len(s.Used) != 0 {
				t.Fatalf("kept as used: %+v", s.Used)
			}
			// what follows finds the vendor well again
			v.useDown.Store(false)
			v.use(nil)
			if out, err := AutoUseGLMReset(context.Background(), v.p); err != nil || out.Code != "" {
				t.Fatalf("tried again at once: %+v, %v", out, err)
			}
			if !c.release {
				if !s.Until.Equal(v.ends) || s.RequestID == "" || !s.RetryAt.IsZero() {
					t.Fatalf("the window isn't reserved to its end: %+v", s)
				}
				return
			}
			if !s.Until.IsZero() || s.RequestID != "" || s.RecordID != 0 || !s.RetryAt.After(time.Now()) {
				t.Fatalf("the window is still reserved: %+v", s)
			}
			s.RetryAt = time.Now().Add(-time.Second)
			_, path, _ := glmResetLocation(v.p)
			if err := writeGLMReset(path, s); err != nil {
				t.Fatal(err)
			}
			if out, err := AutoUseGLMReset(context.Background(), v.p); err != nil || out.Code != "reset" {
				t.Fatalf("after the pause: %+v, %v; want a reset", out, err)
			}
		})
	}
}

// A client that hangs up as its card is being spent doesn't stop the spend
// halfway; one that hung up before it spends nothing and reserves nothing.
func TestGLMAutoResetClientHangsUp(t *testing.T) {
	t.Run("as it is spent", func(t *testing.T) {
		v := newGLMVendor(t)
		ctx, hangUp := context.WithCancel(context.Background())
		defer hangUp()
		v.use(func(http.ResponseWriter, *http.Request) bool {
			hangUp()
			time.Sleep(50 * time.Millisecond) // long enough for a canceled POST to be given up
			return false
		})
		out, err := AutoUseGLMReset(ctx, v.p)
		if err != nil || out.Code != "reset" || out.Unconfirmed {
			t.Fatalf("outcome %+v, %v; want the spend seen through", out, err)
		}
		if s := v.state(t); len(s.Used) != 1 {
			t.Fatalf("kept as used: %+v", s.Used)
		}
	})
	t.Run("before it", func(t *testing.T) {
		v := newGLMVendor(t)
		ctx, hangUp := context.WithCancel(context.Background())
		v.onList = hangUp
		AutoUseGLMReset(ctx, v.p)
		if spent, _ := v.counts(); spent != 0 {
			t.Fatalf("spent %d cards for nobody", spent)
		}
		if s := v.state(t); !s.Until.IsZero() || !s.RetryAt.IsZero() {
			t.Fatalf("the window is reserved: %+v", s)
		}
	})
}

// A card's id and expiry come as numbers or strings, and the one that runs
// out first is found by its time, not by how the time is written.
func TestGLMCardThatRunsOutFirst(t *testing.T) {
	now := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)
	at := func(d time.Duration) time.Time { return now.Add(d) }
	var cards []glmResetCard
	if err := json.Unmarshal(fmt.Appendf(nil, `[
		{"recordId":1,"grantType":"GLOBAL","available":true,"expireTime":"2026-12-22 23:59:59"},
		{"recordId":"9007199254740993","grantType":"GLOBAL","available":true,"expireTime":%d},
		{"recordId":3,"grantType":"GLOBAL","available":true,"expireTime":"%d"},
		{"recordId":4,"grantType":"GLOBAL","available":true,"expireTime":%d},
		{"recordId":5,"grantType":"GLOBAL","available":false,"expireTime":%d},
		{"recordId":"none","grantType":"GLOBAL","available":true,"expireTime":%d},
		{"recordId":7,"grantType":"GLOBAL","available":true,"expireTime":null}
	]`, at(2*time.Hour).UnixMilli(), at(3*time.Hour).Unix(), at(-time.Hour).UnixMilli(), at(time.Hour).UnixMilli(), at(time.Hour).UnixMilli()), &cards); err != nil {
		t.Fatal(err)
	}
	for _, want := range []int64{9007199254740993, 3, 1} {
		c := pickGLMCard(cards, now)
		if c == nil || c.id() != want {
			t.Fatalf("picked %+v, want card %d", c, want)
		}
		c.Available = false
	}
	if c := pickGLMCard(cards, now); c != nil {
		t.Fatalf("picked %+v, want none", c)
	}
}
