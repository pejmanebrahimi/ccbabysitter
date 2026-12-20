package web

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"sync"
	"time"
)

// launchTokenLife is how long a launch token can be used for: long
// enough for a browser that has to start first, short enough that one
// that never arrives is soon worth nothing.
const launchTokenLife = 2 * time.Minute

// printedTokenLife is how long the token in a printed address can be used
// for: long enough to set up an SSH tunnel after the address is printed,
// short enough that an address found later in scrollback or a history is
// worth nothing.
const printedTokenLife = 10 * time.Minute

// launchTokens are the one-time tokens a page is opened with, the way
// Jupyter Server opens its page, so the page's key is never in an address.
// There are two kinds:
//
//   - A launch token goes on the command line of the program that opens a
//     browser, and that command line, often the browser's own too, can be
//     read by every account on the machine. It is exchanged on its first
//     use for this run's session, not the key. Whoever uses it first,
//     which may be another account that read it off that command line,
//     gets no more than that session, which ends when the server does.
//   - A printed token goes in the address CC Babysitter prints for the
//     person to open. It is exchanged on its first use for the key itself,
//     so the page keeps working after a restart. Opening it by a click in
//     a terminal can put it on the command line of the program that opens
//     the browser, where another account could read it in the moment
//     before the page uses it: no worse than the key itself, which the
//     printed address carried before.
//
// Either is then, or after its life, no key at all. They are kept in
// memory only.
type launchTokens struct {
	mu     sync.Mutex
	tokens map[string]heldToken
	now    func() time.Time
}

// heldToken is what a token held stands for.
type heldToken struct {
	until    time.Time // when it stops working
	givesKey bool      // a printed token, exchanged for the key
}

func newLaunchTokens() *launchTokens {
	return &launchTokens{tokens: map[string]heldToken{}, now: time.Now}
}

// randomSecret is 32 random bytes as 64 hex characters, for a launch
// token or a session.
func randomSecret() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		// crypto/rand does not fail on any system Go supports; a secret
		// that could be guessed must never be handed out regardless.
		panic("web: no random bytes for a secret: " + err.Error())
	}
	return hex.EncodeToString(b)
}

// issue makes a new launch token.
func (l *launchTokens) issue() string { return l.add(launchTokenLife, false) }

// issuePrinted makes a new printed token.
func (l *launchTokens) issuePrinted() string { return l.add(printedTokenLife, true) }

func (l *launchTokens) add(life time.Duration, givesKey bool) string {
	tok := randomSecret()
	l.mu.Lock()
	defer l.mu.Unlock()
	l.prune()
	l.tokens[tok] = heldToken{until: l.now().Add(life), givesKey: givesKey}
	return tok
}

// redeem reports whether tok is a token that is still good, and whether
// it is a printed one, and uses it up if it is good, so of any number of
// requests carrying the same token exactly one is let through. Every
// token held is compared in constant time, and an empty one never
// matches.
func (l *launchTokens) redeem(tok string) (ok, givesKey bool) {
	if l == nil || tok == "" {
		return false, false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	l.prune()
	found := ""
	for t := range l.tokens {
		if subtle.ConstantTimeCompare([]byte(t), []byte(tok)) == 1 {
			found = t
		}
	}
	if found == "" {
		return false, false
	}
	givesKey = l.tokens[found].givesKey
	delete(l.tokens, found)
	return true, givesKey
}

// prune drops the tokens whose time is up. The caller holds mu.
func (l *launchTokens) prune() {
	now := l.now()
	for t, held := range l.tokens {
		if !now.Before(held.until) {
			delete(l.tokens, t)
		}
	}
}
