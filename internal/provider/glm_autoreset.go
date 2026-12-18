package provider

// GLM plan keys can spend their own reset cards, independently of ZCode
// sign-ins. The opt-in, the write-ahead reservation and what was spent live
// together, so a restart or an uncertain response cannot spend a second
// card in that window.
import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/yetone/magpie/internal/filelock"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/steady"
)

// glmResetState is one key's. Until, RequestID, RecordID and Window are the
// one reservation there is, whichever window it was made for: while it
// stands, no card of either kind is spent.
type glmResetState struct {
	Enabled   bool      `json:"enabled"`
	Until     time.Time `json:"until,omitzero"`
	RequestID string    `json:"requestId,omitempty"`
	RecordID  int64     `json:"recordId,omitempty"`
	Window    string    `json:"window,omitempty"`
	// RetryAt: a card that certainly wasn't spent is not tried again before
	RetryAt time.Time `json:"retryAt,omitzero"`
	// Used are the cards the vendor said it took, oldest first
	Used []GLMResetUse `json:"used,omitempty"`
}

// GLMResetUse is one reset card magpie spent on a key.
type GLMResetUse struct {
	At          time.Time `json:"at"`
	Window      string    `json:"window"` // the card's: GLMFiveHour or GLMWeek
	Unconfirmed bool      `json:"unconfirmed,omitempty"`
}

// The two kinds of reset card, in the vendor's words. A weekly one starts
// both windows again.
const (
	GLMFiveHour = "FIVE_HOUR"
	GLMWeek     = "WEEK"
)

func (u GLMResetUse) outcome() ResetOutcome {
	o := ResetOutcome{Code: "reset", Windows: 1, Unconfirmed: u.Unconfirmed}
	if u.Window == GLMWeek {
		o.Windows = 2
	}
	return o
}

var (
	// glmSpendTimeout bounds the POST that spends a card, and
	// glmRecoveryTimeout the looks at the quota after it: neither ends
	// with the request that asked
	glmSpendTimeout    = 15 * time.Second
	glmRecoveryTimeout = 15 * time.Second
	// glmRecoveryWaits are the waits before each look: the quota can be
	// told as it was for a moment after the card is taken
	glmRecoveryWaits = []time.Duration{0, 500 * time.Millisecond, time.Second, 2 * time.Second, 3 * time.Second}
)

// GLMRecoveryWaitsForTest has the quota looked at after each of waits.
func GLMRecoveryWaitsForTest(waits ...time.Duration) (restore func()) {
	old := glmRecoveryWaits
	glmRecoveryWaits = waits
	return func() { glmRecoveryWaits = old }
}

// glmResetHost is the one host cards are spent at by themselves. Z.ai has
// the same endpoints, but no card has been spent there to see they work.
const glmResetHost = "open.bigmodel.cn"

func glmResetLocation(p Provider) (root, path string, err error) {
	src, ok := planQuotaSourceOf(p)
	if !ok || !src.sure || hostOf(src.url) != glmResetHost || p.Account != nil || p.Key == "" || p.ZhipuTeam != nil {
		return "", "", fmt.Errorf("auto-reset requires a personal GLM Coding Plan API key of %s", glmResetHost)
	}
	root = strings.TrimSuffix(src.url, "/api/monitor/usage/quota/limit")
	id := fmt.Sprintf("%x", sha256.Sum256([]byte(root+"\x00"+p.Key)))
	return root, filepath.Join(settings.Dir(), "glm-auto-reset", id+".json"), nil
}

func readGLMReset(path string) (glmResetState, error) {
	var s glmResetState
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if len(b) == 0 || string(b) == "null" {
		return s, errors.New("unknown GLM auto-reset state")
	}
	err = json.Unmarshal(b, &s)
	return s, err
}

func writeGLMReset(path string, s glmResetState) error {
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return steady.WriteFile(path, b, 0600)
}

// GLMAutoReset reports the opt-in for this exact key; a failed read is an error.
func GLMAutoReset(p Provider) (bool, error) {
	_, path, err := glmResetLocation(p)
	if err != nil {
		return false, err
	}
	s, err := readGLMReset(path)
	return s.Enabled, err
}

// GLMResetsUsed is what magpie spent of this key's reset cards by itself,
// newest first.
func GLMResetsUsed(p Provider) ([]GLMResetUse, error) {
	_, path, err := glmResetLocation(p)
	if err != nil {
		return nil, err
	}
	s, err := readGLMReset(path)
	slices.Reverse(s.Used)
	return s.Used, err
}

var errGLMResetLocked = errors.New("GLM auto-reset state is locked: a card may be being spent, try again in a moment")

// SetGLMAutoReset keeps an outstanding reservation even when toggled off/on.
func SetGLMAutoReset(p Provider, enabled bool) error {
	_, path, err := glmResetLocation(p)
	if err != nil {
		return err
	}
	unlock, held := filelock.Lock(path+".lock", filelock.Wait)
	defer unlock()
	if !held {
		return errGLMResetLocked
	}
	s, err := readGLMReset(path)
	if err != nil {
		return err
	}
	s.Enabled = enabled
	return writeGLMReset(path, s)
}

// glmResetCard is a card the vendor lists. The id and the expiry come as a
// number or a string, as elsewhere in its API (zcodeNum, zcodeWhen).
type glmResetCard struct {
	RecordID   json.RawMessage `json:"recordId"`
	GrantType  string          `json:"grantType"`
	ExpireTime any             `json:"expireTime"`
	Available  bool            `json:"available"`
}

// id is the card's record id, 0 when it has none that can be read. It is
// read as an integer, never through a float64, which can't hold a long one.
func (c glmResetCard) id() int64 {
	n, err := strconv.ParseInt(strings.Trim(string(c.RecordID), `" `), 10, 64)
	if err != nil {
		return 0
	}
	return n
}

// pickGLMCard is the card of cards that runs out first, of those that can
// be spent at now; nil when there is none.
func pickGLMCard(cards []glmResetCard, now time.Time) *glmResetCard {
	var pick *glmResetCard
	var ends time.Time
	for i := range cards {
		c := &cards[i]
		until := zcodeWhen(c.ExpireTime)
		if !c.Available || c.GrantType == "" || c.id() <= 0 || until == nil || !until.After(now) {
			continue
		}
		if pick == nil || until.Before(ends) {
			pick, ends = c, *until
		}
	}
	return pick
}

// AutoUseGLMReset is called only after all candidates are out of quota.
// It re-reads the personal quota, never spends for MCP limits, and never
// substitutes a weekly card for a five-hour card. At most one card is spent
// before the exhausted window's original deadline, across processes; those
// that asked while it was being spent go through on it too.
//
// ctx bounds the looks before the spend. Once the card is reserved the
// spend is seen through without it: a client that hangs up then would leave
// a card spent, or a window blocked, with nobody knowing which.
func AutoUseGLMReset(ctx context.Context, p Provider) (ResetOutcome, error) {
	asked := time.Now()
	root, path, err := glmResetLocation(p)
	if err != nil {
		return ResetOutcome{}, nil
	}
	s, err := readGLMReset(path)
	if err != nil || !s.Enabled {
		return ResetOutcome{}, err
	}
	unlock, held := filelock.Lock(path+".lock", filelock.Wait)
	defer unlock()
	if !held {
		return ResetOutcome{}, errGLMResetLocked
	}
	s, err = readGLMReset(path)
	if err != nil || !s.Enabled {
		return ResetOutcome{}, err
	}
	if n := len(s.Used); n > 0 && asked.Before(s.Used[n-1].At) {
		return s.Used[n-1].outcome(), nil
	}
	now := time.Now()
	if now.Before(s.Until) || now.Before(s.RetryAt) {
		return ResetOutcome{}, nil
	}
	ctx = p.Via(ctx)
	src, _ := planQuotaSourceOf(p)
	_, ws, err := planWindows(ctx, src, p.Key)
	if err != nil {
		return ResetOutcome{}, err
	}
	var full *QuotaWindow
	for i := range ws {
		w := &ws[i]
		if !w.Aside && w.Used >= 100 && (w.Span == 5*time.Hour || w.Span == 7*24*time.Hour) {
			if w.ResetsAt == nil || !w.ResetsAt.After(now) {
				return ResetOutcome{}, nil
			}
			if full == nil || w.Span > full.Span {
				full = w
			}
		}
	}
	if full == nil {
		return ResetOutcome{}, nil
	}
	var list struct {
		FiveHour []glmResetCard `json:"fiveHourResets"`
		Week     []glmResetCard `json:"weekResets"`
	}
	if err = zcodeGet(ctx, root+"/api/biz/customer-package-reset/list?targetType=PERSONAL", p.Key, &list); err != nil {
		return ResetOutcome{}, err
	}
	cards, kind := list.FiveHour, GLMFiveHour
	if full.Span == 7*24*time.Hour {
		cards, kind = list.Week, GLMWeek
	}
	card := pickGLMCard(cards, now)
	if card == nil {
		return ResetOutcome{}, nil
	}
	if err = ctx.Err(); err != nil {
		return ResetOutcome{}, err // nobody is waiting any more: nothing is spent
	}
	// Reserve before sending. A timeout or a crash keeps the reservation:
	// the vendor may already have spent the card. No automatic second POST.
	s.Until, s.RequestID, s.RecordID, s.Window = *full.ResetsAt, newRedeemID(), card.id(), kind
	if err = writeGLMReset(path, s); err != nil {
		return ResetOutcome{}, err
	}
	ctx = context.WithoutCancel(ctx)
	if unspent, err := postGLMReset(ctx, root, p.Key, s, card.GrantType); err != nil {
		if unspent {
			s.Until, s.RequestID, s.RecordID, s.Window = time.Time{}, "", 0, ""
			s.RetryAt = time.Now().Add(autoResetWait[true])
			if werr := writeGLMReset(path, s); werr != nil {
				err = fmt.Errorf("%w; no card was spent, but the window stays reserved: %v", err, werr)
			}
		}
		return ResetOutcome{}, err
	}
	// The vendor said it took the card: it is spent, whatever the quota
	// reads next, and kept as such at once.
	s.Used = append(s.Used, GLMResetUse{At: time.Now(), Window: kind, Unconfirmed: true})
	if n := len(s.Used) - resetsUsedMost; n > 0 {
		s.Used = s.Used[n:]
	}
	use := &s.Used[len(s.Used)-1]
	if werr := writeGLMReset(path, s); werr != nil {
		log.Printf("keeping that a GLM reset was used to %s: %v", path, werr)
	}
	if ws = glmRecovered(ctx, src, p.Key, full.Span); ws != nil {
		use.Unconfirmed = false
		if werr := writeGLMReset(path, s); werr != nil {
			log.Printf("keeping that a GLM reset was used to %s: %v", path, werr)
		}
		noteKeyAllowance(p, ws, time.Now())
	} else {
		// still told as used up: the request asked again is what finds out
		StaleKeyAllowance(p)
	}
	ForgetPlanQuotas()
	return use.outcome(), nil
}

// postGLMReset spends the card s reserved. unspent says, of an error, that
// the card certainly wasn't: the request never reached the vendor, or the
// vendor refused it.
func postGLMReset(ctx context.Context, root, key string, s glmResetState, grant string) (unspent bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, glmSpendTimeout)
	defer cancel()
	var reached atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		GotConn: func(httptrace.GotConnInfo) { reached.Store(true) },
	})
	body := map[string]any{"targetType": "PERSONAL", "resetType": s.Window, "recordId": s.RecordID, "grantType": grant, "requestId": s.RequestID}
	err = zcodeCall(ctx, http.MethodPost, root+"/api/biz/customer-package-reset/use", key, body, nil)
	return err != nil && (!reached.Load() && neverDialed(err) || glmResetRefused(err)), err
}

// neverDialed says err is a connection that couldn't be made, to the host
// or to the proxy before it. Any other failure may have come after the
// request was sent.
func neverDialed(err error) bool {
	var dns *net.DNSError
	if errors.As(err, &dns) {
		return true
	}
	var op *net.OpError
	return errors.As(err, &op) && (op.Op == "dial" || op.Op == "proxyconnect")
}

// glmResetRefused says err is the vendor's own no to the spend. A 5xx, as
// the status or as the envelope's code, a timeout (408) and a conflict
// (409) may each come of a card that was taken, so they don't count.
func glmResetRefused(err error) bool {
	no := func(n int) bool { return n >= 400 && n != 408 && n != 409 && (n < 500 || n > 599) }
	var bare *accountStatusError
	if errors.As(err, &bare) {
		return no(bare.status)
	}
	var said *zcodeRefusal
	if !errors.As(err, &said) {
		return false
	}
	if said.status < 200 || said.status >= 300 {
		return no(said.status)
	}
	code, cerr := strconv.Atoi(said.code)
	return cerr == nil && no(code)
}

// glmRecovered looks at the key's quota until its window of span reads as
// having room again, and answers the windows it read then; nil when none
// of the looks said so.
func glmRecovered(ctx context.Context, src planQuotaSource, key string, span time.Duration) []QuotaWindow {
	ctx, cancel := context.WithTimeout(ctx, glmRecoveryTimeout)
	defer cancel()
	for _, wait := range glmRecoveryWaits {
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(wait):
		}
		_, ws, err := planWindows(ctx, src, key)
		if err != nil {
			continue // unknown, not recovered
		}
		if slices.ContainsFunc(ws, func(w QuotaWindow) bool { return w.Span == span && !w.Aside && w.Used < 100 }) {
			return ws
		}
	}
	return nil
}
