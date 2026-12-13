// Package moderate is a simple word filter for what visitors type: region
// themes, and hints and nicknames where those are on. It refuses text
// containing a blocked word, after undoing the usual disguises: case,
// accents (Polish letters too), digits and symbols for letters (f4ck,
// $hit), repeated letters (fuuuck), and letters split by spaces or dots
// (f u c k, f.u.c.k).
//
// It's a deny-list, so it catches the obvious and nothing clever. The
// built-in list is below; more words come from blocked.txt in the prompt
// directory (the chart's moderation.blockedWords), re-read live. An entry
// is one of:
//
//	fag      the word itself only ("fags" and "fagot" pass)
//	kurw*    any word starting with it (kurwa, kurwy)
//	*fuck*   anywhere, inside other words and across spaces (whatthefuck)
//
// Use *x* only for words that hide inside nothing innocent: "*cunt*" would
// block Scunthorpe.
package moderate

import (
	"bufio"
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
)

// Builtin is always blocked; the file adds to it. English and Polish slurs
// and the commonest obscenities. Kept short on purpose: words like "cock"
// or "rape" would block Cockerel and Rapeseed on a medieval map, so only
// their unambiguous forms are here.
var Builtin = []string{
	// English
	"*fuck*", "shit", "shits", "shitty", "bullshit", "cunt*", "*nigger*", "*nigga*",
	"*faggot*", "fag", "fags", "retard*", "whore*", "slut*", "rapist*", "rape", "raped", "kike*",
	"spic", "spics", "chink", "chinks", "tranny", "trannies", "porn*", "pussy", "dickhead*",
	"bitch*", "wanker*", "twat*", "nazi*", "hitler*", "heil", "kkk", "jihad*",
	"penis*", "vagina*", "dildo*", "blowjob*", "handjob*", "anal", "cum", "jizz*", "pedo*", "paedo*",
	// Polish
	"*kurw*", "*chuj*", "huj", "huja", "huje", "*pierdol*", "*pierdal*", "*jeban*", "jebac*",
	"jebie*", "jebn*", "zjeb*", "*pizd*", "cipa", "cipy", "cipka*", "cwel*", "ciota*", "dziwk*",
	"szmat*", "pedzio*", "kutas*", "fiut*", "srac*", "gowno*", "zydy", "czarnuch*",
}

// File is the extra list's name in the prompt directory: one entry a line;
// blank lines and lines starting with # are ignored.
const File = "blocked.txt"

// ErrBlocked is the refusal visitors see.
var ErrBlocked = errors.New("that contains a word that isn't allowed here; try something else")

type entry struct {
	token  *regexp.Regexp // against each word ("x" and "x*")
	inside *regexp.Regexp // against the whole text, spaces out ("*x*")
}

type list struct {
	entries []entry
	extra   []string
}

var current atomic.Pointer[list]

func init() { use(nil) }

func use(extra []string) {
	l := &list{extra: extra}
	for _, w := range slices.Concat(Builtin, extra) {
		if e, ok := compile(w); ok {
			l.entries = append(l.entries, e)
		}
	}
	current.Store(l)
}

// compile turns "kurw*" into ^k+u+r+w+ against each word, and "*fuck*"
// into f+u+c+k+ against the whole text with the spaces taken out.
func compile(w string) (entry, bool) {
	w = strings.TrimSpace(w)
	anywhere := strings.HasPrefix(w, "*") && strings.HasSuffix(w, "*") && len(w) > 2
	stem := strings.HasSuffix(w, "*")
	letters := strings.ReplaceAll(fold(strings.Trim(w, "*")), " ", "")
	if len([]rune(letters)) < 2 {
		return entry{}, false
	}
	var b strings.Builder
	// Each run of a letter may repeat but not shrink: "faggot" is
	// fa(gg+)ot, so it catches "fagggot" and lets "fagot" (bassoon) pass.
	rs := []rune(letters)
	for i := 0; i < len(rs); {
		j := i
		for j < len(rs) && rs[j] == rs[i] {
			j++
		}
		b.WriteString(strings.Repeat(regexp.QuoteMeta(string(rs[i])), j-i) + "+")
		i = j
	}
	pat := b.String()
	switch {
	case anywhere:
		return entry{inside: regexp.MustCompile(pat)}, true
	case stem:
		return entry{token: regexp.MustCompile("^" + pat)}, true
	}
	return entry{token: regexp.MustCompile("^" + pat + "$")}, true
}

// leet maps look-alike characters to letters.
var leet = map[rune]rune{
	'0': 'o', '1': 'i', '3': 'e', '4': 'a', '5': 's', '7': 't', '8': 'b', '9': 'g',
	'@': 'a', '$': 's', '!': 'i', '|': 'i', '€': 'e', '£': 'l',
}

// accents maps accented letters (Polish first) to plain ones.
var accents = map[rune]rune{
	'ą': 'a', 'ć': 'c', 'ę': 'e', 'ł': 'l', 'ń': 'n', 'ó': 'o', 'ś': 's', 'ź': 'z', 'ż': 'z',
	'á': 'a', 'à': 'a', 'â': 'a', 'ä': 'a', 'ã': 'a', 'å': 'a', 'é': 'e', 'è': 'e', 'ê': 'e', 'ë': 'e',
	'í': 'i', 'ì': 'i', 'î': 'i', 'ï': 'i', 'ò': 'o', 'ô': 'o', 'ö': 'o', 'õ': 'o', 'ú': 'u', 'ù': 'u',
	'û': 'u', 'ü': 'u', 'ý': 'y', 'ÿ': 'y', 'ç': 'c', 'ñ': 'n', 'š': 's', 'ž': 'z', 'č': 'c', 'ř': 'r',
}

// fold lowercases and maps look-alikes and accents; anything else that
// isn't a letter becomes a space.
func fold(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if m, ok := leet[r]; ok {
			r = m
		} else if m, ok := accents[r]; ok {
			r = m
		}
		if unicode.IsLetter(r) {
			b.WriteRune(r)
		} else {
			b.WriteRune(' ')
		}
	}
	return b.String()
}

// words splits folded text into words, joining runs of single letters
// ("f u c k" is one word, "fuck").
func words(folded string) []string {
	var out []string
	run := ""
	for _, w := range strings.Fields(folded) {
		if len([]rune(w)) == 1 {
			run += w
			continue
		}
		if run != "" {
			out = append(out, run)
			run = ""
		}
		out = append(out, w)
	}
	if run != "" {
		out = append(out, run)
	}
	return out
}

// Allowed reports whether s has no blocked word.
func Allowed(s string) bool {
	folded := fold(s)
	ws := words(folded)
	squashed := strings.Join(ws, "")
	for _, e := range current.Load().entries {
		if e.inside != nil {
			if e.inside.MatchString(squashed) {
				return false
			}
			continue
		}
		for _, w := range ws {
			if e.token.MatchString(w) {
				return false
			}
		}
	}
	return true
}

// Load reads dir/blocked.txt; a missing file is an empty list.
func Load(dir string) ([]string, error) {
	f, err := os.Open(filepath.Join(dir, File))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if l := strings.TrimSpace(sc.Text()); l != "" && !strings.HasPrefix(l, "#") {
			out = append(out, l)
		}
	}
	return out, sc.Err()
}

// Watch loads dir now and every interval until ctx ends.
func Watch(ctx context.Context, dir string, interval time.Duration, log *slog.Logger) {
	reload := func() {
		extra, err := Load(dir)
		if err != nil {
			log.Warn("blocked words not read", "dir", dir, "err", err)
			return
		}
		if !slices.Equal(extra, current.Load().extra) {
			use(extra)
			log.Info("blocked words loaded", "builtin", len(Builtin), "extra", len(extra))
		}
	}
	reload()
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			reload()
		}
	}
}
